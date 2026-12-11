# Hand-off tier for install.ps1 (Windows only): the Windows counterpart of
# tests/install/handoff. It installs TypeScript agent-config with its install.sh under Git
# Bash, then takes that install over with install.ps1 from a snapshot release.
#
# Everything happens under a fresh temp root that stands in for the user profile
# (USERPROFILE, and HOME for Git Bash); the user PATH value in the registry is restored at the
# end. The shell running this script also runs install.ps1. Bash commands carry no double
# quotes, and the root path no spaces, so Windows PowerShell 5.1 passes them through too.
param(
    [Parameter(Mandatory = $true)][string]$Dist,
    [Parameter(Mandatory = $true)][string]$ReleaseServer,
    [Parameter(Mandatory = $true)][string]$WantPre,
    [Parameter(Mandatory = $true)][string]$TsRef,
    [string]$TsRepo = 'https://github.com/elvisgastelum/agent-config.git'
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

if ($env:OS -ne 'Windows_NT') { throw 'handoff.ps1 runs on Windows only' }

$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$installer = Join-Path $repoRoot 'install.ps1'
$Dist = (Resolve-Path -LiteralPath $Dist).Path
$ReleaseServer = (Resolve-Path -LiteralPath $ReleaseServer).Path
$shell = (Get-Process -Id $PID).Path
$shellName = [IO.Path]::GetFileNameWithoutExtension($shell)

$gitBash = Join-Path $env:ProgramFiles 'Git\bin\bash.exe'
if (-not (Test-Path -LiteralPath $gitBash -PathType Leaf)) { throw "Git Bash not found at $gitBash" }

# ---- small helpers

function Write-Step([string]$Message) {
    Write-Host ''
    Write-Host "=== $Message"
}

function Confirm-That([bool]$Condition, [string]$Message) {
    if (-not $Condition) { throw "handoff FAIL ($shellName): $Message" }
}

function Confirm-Path([string]$Path) {
    Confirm-That (Test-Path -LiteralPath $Path) "expected to exist: $Path"
}

function Confirm-NoPath([string]$Path) {
    Confirm-That (-not (Test-Path -LiteralPath $Path)) "expected to be gone: $Path"
}

# Run a program with extra process environment variables (a $null value removes the
# variable), restore the environment afterwards, and return its exit code and output.
function Invoke-Native([string]$Exe, [string[]]$ArgList, [hashtable]$EnvVars) {
    $saved = @{}
    foreach ($name in $EnvVars.Keys) {
        $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
        [Environment]::SetEnvironmentVariable($name, $EnvVars[$name], 'Process')
    }
    # Windows PowerShell 5.1 throws on stderr records under ErrorActionPreference Stop.
    $savedPreference = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $out = & $Exe @ArgList 2>&1
        $code = $LASTEXITCODE
    }
    finally {
        $ErrorActionPreference = $savedPreference
        foreach ($name in $saved.Keys) {
            [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process')
        }
    }
    $lines = @()
    foreach ($item in @($out)) {
        if ($item -is [System.Management.Automation.ErrorRecord]) {
            $lines += $item.Exception.Message
        } else {
            $lines += "$item"
        }
    }
    $text = $lines -join "`n"
    Write-Host "--- $Exe $($ArgList -join ' ') (exit $code)"
    Write-Host $text
    return [pscustomobject]@{ Code = $code; Output = $text }
}

# The Git Bash spelling of a Windows path: D:\a\b is /d/a/b.
function ConvertTo-BashPath([string]$Path) {
    return '/' + $Path.Substring(0, 1).ToLowerInvariant() + $Path.Substring(2).Replace('\', '/')
}

function Read-Text([string]$Path) {
    return [IO.File]::ReadAllText($Path)
}

# ---- user PATH in the registry (HKCU\Environment, value Path, names left unexpanded)

function Get-UserPathState {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment')
    try {
        $exists = @($key.GetValueNames()) -contains 'Path'
        $value = ''
        $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        if ($exists) {
            $value = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            $kind = $key.GetValueKind('Path')
        }
        return [pscustomobject]@{ Exists = $exists; Value = $value; Kind = $kind }
    }
    finally { $key.Dispose() }
}

function Restore-UserPathState($State) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    try {
        if ($State.Exists) { $key.SetValue('Path', $State.Value, $State.Kind) }
        else { $key.DeleteValue('Path', $false) }
    }
    finally { $key.Dispose() }
}

# ---- run

$baseTemp = $env:RUNNER_TEMP
if ([string]::IsNullOrEmpty($baseTemp)) { $baseTemp = [IO.Path]::GetTempPath() }
$root = Join-Path $baseTemp ("agi-handoff-$shellName-" + [IO.Path]::GetRandomFileName().Replace('.', ''))
$userProfile = Join-Path $root 'profile'
$bin = Join-Path $userProfile '.local\bin'
$data = Join-Path $userProfile '.local\share\agent-config'
$claude = Join-Path $userProfile '.claude'
$settings = Join-Path $claude 'settings.json'
$hooksDir = Join-Path $claude 'hooks\agent-config'
New-Item -ItemType Directory -Path $claude -Force | Out-Null
New-Item -ItemType Directory -Path (Join-Path $root 'ghconfig') | Out-Null
Write-Host "handoff: shell $shell, root $root"

# Every program sees the temp profile; Git Bash gets it as HOME too.
$profileEnv = @{
    USERPROFILE          = $userProfile
    HOME                 = (ConvertTo-BashPath $userProfile)
    XDG_DATA_HOME        = $null
    XDG_CONFIG_HOME      = $null
    XDG_STATE_HOME       = $null
    AGENT_CONFIG_HOME    = $null
    AGENT_CONFIG_BIN_DIR = $null
    AGI_VERSION          = $null
    GH_TOKEN             = $null
    GITHUB_TOKEN         = $null
    GH_CONFIG_DIR        = (Join-Path $root 'ghconfig')
}

function Invoke-Bash([string]$Script) {
    return Invoke-Native $gitBash @('-c', $Script) $profileEnv
}

function Invoke-Installer([string[]]$ScriptArgs, [string]$BaseUrl) {
    $envVars = $profileEnv.Clone()
    $envVars['AGI_RELEASE_BASE_URL'] = $BaseUrl
    $all = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $installer) + $ScriptArgs
    return Invoke-Native $shell $all $envVars
}

$originalPath = Get-UserPathState
$server = $null
try {
    $urlFile = Join-Path $root 'pre.url'
    $server = Start-Process -FilePath $ReleaseServer -ArgumentList @('-dir', ('"{0}"' -f $Dist), '-url-file', ('"{0}"' -f $urlFile)) `
        -PassThru -WindowStyle Hidden -RedirectStandardOutput (Join-Path $root 'server.out.log') `
        -RedirectStandardError (Join-Path $root 'server.err.log')
    $deadline = (Get-Date).AddSeconds(60)
    while (-not (Test-Path -LiteralPath $urlFile)) {
        if ($server.HasExited) { throw ('release server exited early: ' + (Read-Text (Join-Path $root 'server.err.log'))) }
        if ((Get-Date) -gt $deadline) { throw "release server did not write $urlFile within 60 s" }
        Start-Sleep -Milliseconds 200
    }
    $preUrl = (Read-Text $urlFile).Trim()

    Write-Step 'TypeScript install under Git Bash'
    [IO.File]::WriteAllText($settings, "{`n  `"theme`": `"dark`"`n}`n")
    [IO.File]::WriteAllText((Join-Path $claude 'CLAUDE.md'), "# mine`n")
    $r = Invoke-Bash ("curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/$TsRef/install.sh | " +
        "AGENT_CONFIG_REPO='$TsRepo' AGENT_CONFIG_REF='$TsRef' AGENT_CONFIG_NO_RUN=1 bash")
    Confirm-That ($r.Code -eq 0) 'the TypeScript install.sh failed'
    Confirm-Path (Join-Path $data 'dist\cli.mjs')
    Confirm-Path (Join-Path $bin 'agent-config')
    foreach ($item in @('model-ladder', 'commit', 'statusline', 'planning')) {
        $r = Invoke-Bash "`$HOME/.local/bin/agent-config install $item --yes --runtime claude"
        Confirm-That ($r.Code -eq 0) "agent-config install $item failed"
    }
    $before = Read-Text $settings
    Confirm-That ($before.Contains('.mjs')) "the TypeScript install wrote no node hook to $settings"
    $mjs = @(Get-ChildItem -LiteralPath $hooksDir -Filter '*.mjs' -File | ForEach-Object { $_.FullName })
    Confirm-That ($mjs.Count -gt 0) "no .mjs hooks in $hooksDir"
    $wrappers = @{}
    foreach ($name in @('agent-config', 'model-ladder', 'agi')) {
        $p = Join-Path $bin $name
        if (Test-Path -LiteralPath $p -PathType Leaf) { $wrappers[$p] = Read-Text $p }
    }

    Write-Step 'a failed finish-upgrade leaves the TypeScript install working'
    # A read-only settings.json cannot be replaced, so the hook swap fails and rolls back.
    Set-ItemProperty -LiteralPath $settings -Name IsReadOnly -Value $true
    try {
        $r = Invoke-Installer @('-Pre') $preUrl
    }
    finally {
        Set-ItemProperty -LiteralPath $settings -Name IsReadOnly -Value $false
    }
    Confirm-That ($r.Code -ne 0) 'install.ps1 succeeded although finish-upgrade could not write settings.json'
    Confirm-That ($r.Output.Contains('finish-upgrade failed')) 'the failure does not say finish-upgrade failed'
    Confirm-That ((Read-Text $settings) -ceq $before) "$settings changed"
    foreach ($m in $mjs) { Confirm-Path $m }
    foreach ($p in $wrappers.Keys) {
        Confirm-Path $p
        Confirm-That ((Read-Text $p) -ceq $wrappers[$p]) "$p changed"
    }
    Confirm-NoPath (Join-Path $bin 'agi.exe')
    Confirm-NoPath (Join-Path $bin 'agi.receipt.json')
    Confirm-NoPath (Join-Path $data 'bin\agi.target')
    $r = Invoke-Bash '$HOME/.local/bin/agent-config --version'
    Confirm-That (($r.Code -eq 0) -and $r.Output.Contains('0.26')) 'the TypeScript agent-config no longer runs'

    Write-Step 'install.ps1 takes the TypeScript install over'
    $r = Invoke-Installer @('-Pre') $preUrl
    Confirm-That ($r.Code -eq 0) 'install.ps1 failed to take over the TypeScript install'
    Confirm-That ($r.Output.Contains('finish-upgrade took over the TypeScript install')) 'install.ps1 did not run finish-upgrade'
    $after = Read-Text $settings
    Confirm-That (-not $after.Contains('.mjs')) "$settings still runs a .mjs hook"
    Confirm-That (-not $after.Contains('node ')) "$settings still runs node"
    Confirm-That ($after.Contains('agi.exe')) "$settings runs no agi.exe hook"
    Confirm-That (@(Get-ChildItem -LiteralPath $hooksDir -Filter '*.mjs' -File -ErrorAction SilentlyContinue).Count -eq 0) "a .mjs hook is left in $hooksDir"
    Confirm-NoPath (Join-Path $data 'dist\cli.mjs')
    Confirm-NoPath (Join-Path $data '.git')
    foreach ($p in $wrappers.Keys) { Confirm-NoPath $p }
    $agi = Join-Path $bin 'agi.exe'
    Confirm-Path $agi
    Confirm-Path (Join-Path $data 'bin\agi.exe')
    Confirm-That ((Read-Text (Join-Path $data 'bin\agi.target')) -eq ($agi + "`n")) 'agi.target does not name the installed agi.exe'
    Confirm-That ((Read-Text (Join-Path $bin 'agi.receipt.json')).Contains('"method": "install.ps1"')) 'the receipt is not an install.ps1 receipt'

    $r = Invoke-Native $agi @('--version') $profileEnv
    Confirm-That ($r.Output.Contains($WantPre)) "agi --version does not report $WantPre"
    $r = Invoke-Native $agi @('doctor') $profileEnv
    Confirm-That (-not $r.Output.Contains('typescript install')) 'agi doctor still sees a TypeScript install'
    $r = Invoke-Native $agi @('finish-upgrade', '--dry-run') $profileEnv
    Confirm-That ($r.Code -eq 0) 'a second finish-upgrade fails'

    Write-Step 'install.ps1 again finds nothing to take over'
    $r = Invoke-Installer @('-Pre') $preUrl
    Confirm-That ($r.Code -eq 0) 'reinstall failed'
    Confirm-That (-not $r.Output.Contains('TypeScript')) 'reinstall still finds a TypeScript install'

    Write-Step 'uninstall'
    $r = Invoke-Installer @('-Uninstall') $preUrl
    Confirm-That ($r.Code -eq 0) 'uninstall failed'
    Confirm-NoPath $agi
    Confirm-NoPath (Join-Path $data 'bin\agi.target')

    Write-Host ''
    Write-Host "handoff ($shellName): all checks passed"
}
finally {
    if ($null -ne $server -and -not $server.HasExited) { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
    Restore-UserPathState $originalPath
}
exit 0
