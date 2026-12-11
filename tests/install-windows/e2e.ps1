# End-to-end tier for install.ps1 (Windows only). CI runs it once under pwsh and once under
# Windows PowerShell 5.1; the shell running this script is also the shell that runs install.ps1.
#
# Everything happens under a fresh temp root: release servers serve the snapshot dists, installs
# go to directories below the root, XDG_DATA_HOME points into the root, and the user PATH value in
# the registry is restored at the end.
param(
    [Parameter(Mandatory = $true)][string]$Dist,
    [Parameter(Mandatory = $true)][string]$StableDist,
    [Parameter(Mandatory = $true)][string]$ReleaseServer,
    [Parameter(Mandatory = $true)][string]$WantPre,
    [Parameter(Mandatory = $true)][string]$WantStable
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

if ($env:OS -ne 'Windows_NT') { throw 'e2e.ps1 runs on Windows only' }
Add-Type -AssemblyName System.IO.Compression.FileSystem

$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$installer = Join-Path $repoRoot 'install.ps1'
$Dist = (Resolve-Path -LiteralPath $Dist).Path
$StableDist = (Resolve-Path -LiteralPath $StableDist).Path
$ReleaseServer = (Resolve-Path -LiteralPath $ReleaseServer).Path
$shell = (Get-Process -Id $PID).Path
$shellName = [IO.Path]::GetFileNameWithoutExtension($shell)
$utf8NoBom = New-Object System.Text.UTF8Encoding($false)

# The release server serves the snapshot under both repositories; -Pre takes
# agent-config on a tie with the legacy binary repo (docs/release.md).
$agiRepo = 'elvisgastelum/agent-config'
$preAsset = "agent-config_${WantPre}_windows_amd64.zip"

# ---- small helpers

function Write-Step([string]$Message) {
    Write-Host ''
    Write-Host "=== $Message"
}

function Confirm-That([bool]$Condition, [string]$Message) {
    if (-not $Condition) { throw "e2e FAIL ($shellName): $Message" }
}

function Confirm-Path([string]$Path) {
    Confirm-That (Test-Path -LiteralPath $Path) "expected to exist: $Path"
}

function Confirm-NoPath([string]$Path) {
    Confirm-That (-not (Test-Path -LiteralPath $Path)) "expected to be gone: $Path"
}

function Confirm-OutputText([string]$Text, [string]$Needle, [string]$What) {
    Confirm-That ($Text.Contains($Needle)) "${What}: output does not contain [$Needle]"
}

# Run a program with extra process environment variables (a $null value removes the variable),
# restore the environment afterwards, and return its exit code and output. stderr goes to a file
# so that it never turns into a PowerShell error record.
function Invoke-Native([string]$Exe, [string[]]$ArgList, [hashtable]$EnvVars) {
    $saved = @{}
    foreach ($name in $EnvVars.Keys) {
        $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
        [Environment]::SetEnvironmentVariable($name, $EnvVars[$name], 'Process')
    }
    # stderr is merged as error records (2>&1) and split off again below: a file
    # redirect in Windows PowerShell 5.1 wraps each stderr line at the console
    # width. 5.1 also throws on those records under ErrorActionPreference Stop,
    # so Continue is set around the call.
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
    $outLines = @()
    $errLines = @()
    foreach ($item in @($out)) {
        if ($item -is [System.Management.Automation.ErrorRecord]) {
            $errLines += $item.Exception.Message
        } else {
            $outLines += "$item"
        }
    }
    $stdout = $outLines -join "`n"
    $stderr = $errLines -join "`n"
    $combined = $stdout + "`n" + $stderr
    Write-Host "--- $Exe $($ArgList -join ' ') (exit $code)"
    Write-Host $combined
    return [pscustomobject]@{ Code = $code; Stdout = $stdout.Trim(); Output = $combined }
}

# Environment every install.ps1 run gets: data dir inside the root, gh never signed in.
function Get-BaseEnv([string]$BaseUrl) {
    return @{
        XDG_DATA_HOME        = (Join-Path $script:Root 'data')
        GH_CONFIG_DIR        = (Join-Path $script:Root 'ghconfig')
        GH_TOKEN             = $null
        GITHUB_TOKEN         = $null
        AGI_VERSION          = $null
        AGENT_CONFIG_BIN_DIR = $null
        AGI_RELEASE_BASE_URL = $BaseUrl
    }
}

# Run install.ps1 as a child of the shell under test.
function Invoke-Installer([string[]]$ScriptArgs, [string]$BaseUrl) {
    $all = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', $installer) + $ScriptArgs
    return Invoke-Native $shell $all (Get-BaseEnv $BaseUrl)
}

function Get-FileSha256([string]$Path) {
    return (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLowerInvariant()
}

# SHA-256 of one entry of a zip, without extracting it.
function Get-ZipEntrySha256([string]$Zip, [string]$Entry) {
    $archive = [IO.Compression.ZipFile]::OpenRead($Zip)
    try {
        $item = $archive.GetEntry($Entry)
        Confirm-That ($null -ne $item) "$Zip has no entry $Entry"
        $stream = $item.Open()
        try {
            $sha = [Security.Cryptography.SHA256]::Create()
            $hash = $sha.ComputeHash($stream)
            return ([BitConverter]::ToString($hash) -replace '-', '').ToLowerInvariant()
        }
        finally { $stream.Dispose() }
    }
    finally { $archive.Dispose() }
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

# How many entries of the user PATH equal $Dir (trimmed, trailing backslash ignored, any case).
function Get-UserPathCount([string]$Dir) {
    $want = $Dir.Trim().TrimEnd('\')
    $found = @((Get-UserPathState).Value.Split(';') | Where-Object {
            [Environment]::ExpandEnvironmentVariables($_).Trim().TrimEnd('\') -ieq $want
        })
    return $found.Count
}

# ---- release servers

$script:Servers = @()

# Start releaseserver for a dist dir and return its base URL.
function Start-ReleaseServer([string]$DistDir, [string]$Name, [bool]$Stable) {
    $urlFile = Join-Path $script:Root "$Name.url"
    $argList = @('-dir', ('"{0}"' -f $DistDir), '-url-file', ('"{0}"' -f $urlFile))
    if ($Stable) { $argList += '-stable' }
    $proc = Start-Process -FilePath $ReleaseServer -ArgumentList $argList -PassThru -WindowStyle Hidden `
        -RedirectStandardOutput (Join-Path $script:Root "$Name.out.log") `
        -RedirectStandardError (Join-Path $script:Root "$Name.err.log")
    $script:Servers += $proc
    $deadline = (Get-Date).AddSeconds(60)
    while (-not (Test-Path -LiteralPath $urlFile)) {
        if ($proc.HasExited) {
            $errText = [IO.File]::ReadAllText((Join-Path $script:Root "$Name.err.log"))
            throw "release server $Name exited early: $errText"
        }
        if ((Get-Date) -gt $deadline) { throw "release server $Name did not write $urlFile within 60 s" }
        Start-Sleep -Milliseconds 200
    }
    $url = ([IO.File]::ReadAllText($urlFile)).Trim()
    Write-Host "release server $Name serves $DistDir at $url"
    return $url
}

# ---- run

$baseTemp = $env:RUNNER_TEMP
if ([string]::IsNullOrEmpty($baseTemp)) { $baseTemp = [IO.Path]::GetTempPath() }
$script:Root = Join-Path $baseTemp ("agi-e2e-$shellName-" + [IO.Path]::GetRandomFileName().Replace('.', ''))
New-Item -ItemType Directory -Path $script:Root | Out-Null
New-Item -ItemType Directory -Path (Join-Path $script:Root 'ghconfig') | Out-Null
$root = $script:Root
Write-Host "e2e: shell $shell, root $root"

$originalPath = Get-UserPathState
try {
    $preUrl = Start-ReleaseServer $Dist 'pre' $false
    $stableUrl = Start-ReleaseServer $StableDist 'stable' $true

    $bin = Join-Path $root 'bin'
    $dataBin = Join-Path $root 'data\agent-config\bin'
    $launcher = Join-Path $dataBin 'agi.exe'
    $targetFile = Join-Path $dataBin 'agi.target'

    # 1. pre install
    Write-Step '1. install the pre-release snapshot'
    $r = Invoke-Installer @('-Pre', '-BinDir', $bin) $preUrl
    Confirm-That ($r.Code -eq 0) "pre install exited $($r.Code)"
    Confirm-OutputText $r.Output 'only the SHA-256 checksum was verified' 'pre install'
    $v = Invoke-Native (Join-Path $bin 'agi.exe') @('--version') @{}
    Confirm-That ($v.Stdout -ceq $WantPre) "agi --version is [$($v.Stdout)], want [$WantPre]"

    $receiptPath = Join-Path $bin 'agi.receipt.json'
    $receiptBytes = [IO.File]::ReadAllBytes($receiptPath)
    Confirm-That (-not ($receiptBytes[0] -eq 0xEF -and $receiptBytes[1] -eq 0xBB)) 'receipt starts with a BOM'
    Confirm-That (-not ($receiptBytes -contains 13)) 'receipt contains CR'
    Confirm-That ($receiptBytes[$receiptBytes.Length - 1] -eq 10 -and $receiptBytes[$receiptBytes.Length - 2] -eq 125) 'receipt does not end with "}" and LF'
    $receiptText = [Text.Encoding]::UTF8.GetString($receiptBytes)
    $sha = Get-FileSha256 (Join-Path $Dist $preAsset)
    # Exact layout and key order from the spec; only installed_at is a pattern.
    $layout = '^\{\n  "schema": 1,\n  "method": "install\.ps1",\n  "channel": "pre",\n' +
        '  "version": "' + [regex]::Escape($WantPre) + '",\n' +
        '  "repo": "' + [regex]::Escape($agiRepo) + '",\n' +
        '  "asset": "' + [regex]::Escape($preAsset) + '",\n' +
        '  "sha256": "' + $sha + '",\n  "signature": "none",\n' +
        '  "installed_at": "\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"\n\}\n\z'
    Confirm-That ([regex]::IsMatch($receiptText, $layout)) "receipt layout is not as specified:`n$receiptText"
    $receipt = $receiptText | ConvertFrom-Json
    Confirm-That ($receipt.schema -eq 1 -and $receipt.method -ceq 'install.ps1') 'receipt schema/method'
    Confirm-That ($receipt.sha256 -ceq $sha) 'receipt sha256 differs from the served zip'

    # agi must accept the receipt as an install it may update.
    $su = Invoke-Native (Join-Path $bin 'agi.exe') @('self-update', '--dry-run', '--json') @{ AGI_RELEASE_BASE_URL = $preUrl }
    Confirm-That ($su.Code -eq 0) "self-update --dry-run --json exited $($su.Code)"
    $suJson = $su.Stdout | ConvertFrom-Json
    Confirm-That ($suJson.check.updatable -eq $true) 'self-update did not accept the install receipt (check.updatable is not true)'
    Confirm-That ($suJson.check.method -ceq 'install.ps1') "self-update method is [$($suJson.check.method)]"
    Confirm-That ($suJson.check.current.version -ceq $WantPre) "self-update current version is [$($suJson.check.current.version)]"
    Confirm-That ($suJson.updated -eq $false) 'self-update --dry-run reported updated'

    Confirm-Path $launcher
    Confirm-That ((Get-FileSha256 $launcher) -ceq (Get-ZipEntrySha256 (Join-Path $Dist $preAsset) 'agi-hook-shim.exe')) 'launcher is not the agi-hook-shim.exe of the zip'
    $targetBytes = [IO.File]::ReadAllBytes($targetFile)
    $wantTarget = $utf8NoBom.GetBytes((Join-Path $bin 'agi.exe') + "`n")
    Confirm-That ([Convert]::ToBase64String($targetBytes) -ceq [Convert]::ToBase64String($wantTarget)) 'agi.target is not the UTF-8 path of bin\agi.exe plus LF'
    $lv = Invoke-Native $launcher @('--version') @{}
    Confirm-That ($lv.Code -eq 0 -and $lv.Stdout -ceq $WantPre) "launcher --version is [$($lv.Stdout)], want [$WantPre]"
    Confirm-That ((Get-UserPathCount $bin) -eq 1) 'user PATH does not contain the bin dir exactly once'

    # 2. same install again
    Write-Step '2. re-run the same install'
    $r = Invoke-Installer @('-Pre', '-BinDir', $bin) $preUrl
    Confirm-That ($r.Code -eq 0) "second install exited $($r.Code)"
    Confirm-That ((Get-UserPathCount $bin) -eq 1) 'second install duplicated the bin dir in the user PATH'
    Confirm-OutputText $r.Output 'is already on your user PATH' 'second install'

    # 2a. reinstall while agi.exe runs: `agi hook read-guard` blocks in io.ReadAll(stdin)
    # until stdin closes, so the process holds <bin>\agi.exe for as long as we want.
    Write-Step '2a. reinstall while agi.exe runs'
    $agiExe = Join-Path $bin 'agi.exe'
    $holdInfo = New-Object System.Diagnostics.ProcessStartInfo
    $holdInfo.FileName = $agiExe
    $holdInfo.Arguments = 'hook read-guard'
    $holdInfo.UseShellExecute = $false
    $holdInfo.CreateNoWindow = $true
    $holdInfo.RedirectStandardInput = $true
    $holdInfo.RedirectStandardOutput = $true
    $holdInfo.RedirectStandardError = $true
    $holdInfo.EnvironmentVariables['XDG_DATA_HOME'] = (Join-Path $root 'data')
    $holder = [System.Diagnostics.Process]::Start($holdInfo)
    try {
        Start-Sleep -Milliseconds 500
        Confirm-That (-not $holder.HasExited) "the agi hook process exited early (exit $($holder.ExitCode)); it must hold agi.exe"
        $r = Invoke-Installer @('-Pre', '-BinDir', $bin) $preUrl
        Confirm-That ($r.Code -eq 0) "reinstall while agi.exe runs exited $($r.Code)"
        $v = Invoke-Native $agiExe @('--version') @{}
        Confirm-That ($v.Stdout -ceq $WantPre) "agi --version after the reinstall is [$($v.Stdout)], want [$WantPre]"
        Confirm-Path ($agiExe + '.old')
        $targetBytes = [IO.File]::ReadAllBytes($targetFile)
        $wantTarget = $utf8NoBom.GetBytes($agiExe + "`n")
        Confirm-That ([Convert]::ToBase64String($targetBytes) -ceq [Convert]::ToBase64String($wantTarget)) 'agi.target changed after the reinstall'
        $lv = Invoke-Native $launcher @('--version') @{}
        Confirm-That ($lv.Code -eq 0 -and $lv.Stdout -ceq $WantPre) "launcher --version after the reinstall is [$($lv.Stdout)], want [$WantPre]"
        foreach ($dir in @($bin, $dataBin)) {
            $junk = @(Get-ChildItem -LiteralPath $dir -Force | Where-Object {
                    $_.Name -like '*.new' -or $_.Name -like 'agi.exe.old.*' -or $_.Name -like '.agi.install.*' -or
                    $_.Name -like '*.install-backup.*' -or $_.Name -like '*.install.*' -or $_.Name -like '*.updating'
                })
            Confirm-That ($junk.Count -eq 0) "leftover files in ${dir}: $(($junk | ForEach-Object { $_.Name }) -join ', ')"
        }
    }
    finally {
        if (-not $holder.HasExited) {
            $holder.StandardInput.Close()
            if (-not $holder.WaitForExit(5000)) { $holder.Kill() }
        }
        $holder.WaitForExit()
        $holder.Dispose()
    }
    # agi removes agi.exe.old at its next start; allow a moment for the handle to release.
    $cleanDeadline = (Get-Date).AddSeconds(3)
    do {
        $v = Invoke-Native $agiExe @('--version') @{}
        if (-not (Test-Path -LiteralPath ($agiExe + '.old'))) { break }
        Start-Sleep -Milliseconds 200
    } while ((Get-Date) -lt $cleanDeadline)
    Confirm-NoPath ($agiExe + '.old')

    # 2b. reinstall while agi.exe is locked (no FILE_SHARE_DELETE, so it cannot be renamed)
    Write-Step '2b. reinstall while agi.exe is locked'
    $hashBefore = Get-FileSha256 $agiExe
    $receiptBefore = [Convert]::ToBase64String([IO.File]::ReadAllBytes($receiptPath))
    $targetBefore = [Convert]::ToBase64String([IO.File]::ReadAllBytes($targetFile))
    $lock = [IO.File]::Open($agiExe, 'Open', 'Read', 'Read')
    try {
        $r = Invoke-Installer @('-Pre', '-BinDir', $bin) $preUrl
    }
    finally {
        $lock.Dispose()
    }
    Confirm-That ($r.Code -ne 0) 'reinstall over a locked agi.exe succeeded'
    Confirm-OutputText $r.Output 'close agi and run the installer again' 'locked reinstall'
    Confirm-That ((Get-FileSha256 $agiExe) -ceq $hashBefore) 'agi.exe changed after the failed reinstall'
    Confirm-That ([Convert]::ToBase64String([IO.File]::ReadAllBytes($receiptPath)) -ceq $receiptBefore) 'the receipt changed after the failed reinstall'
    Confirm-That ([Convert]::ToBase64String([IO.File]::ReadAllBytes($targetFile)) -ceq $targetBefore) 'agi.target changed after the failed reinstall'
    foreach ($dir in @($bin, $dataBin)) {
        $left = @(Get-ChildItem -LiteralPath $dir -Filter '*.new' -Force)
        Confirm-That ($left.Count -eq 0) "a .new file remains in $dir after the failed reinstall"
    }

    # 2c. the launcher is locked: agi.exe is swapped first, then the launcher swap
    # fails, so agi.exe must be rolled back to the previous binary.
    Write-Step '2c. reinstall while the hook launcher is locked'
    $hashBefore = Get-FileSha256 $agiExe
    $launcherHashBefore = Get-FileSha256 $launcher
    $receiptBefore = [Convert]::ToBase64String([IO.File]::ReadAllBytes($receiptPath))
    $targetBefore = [Convert]::ToBase64String([IO.File]::ReadAllBytes($targetFile))
    $lock = [IO.File]::Open($launcher, 'Open', 'Read', 'Read')
    try {
        $r = Invoke-Installer @('-Pre', '-BinDir', $bin) $preUrl
    }
    finally {
        $lock.Dispose()
    }
    Confirm-That ($r.Code -ne 0) 'reinstall over a locked launcher succeeded'
    Confirm-OutputText $r.Output 'close agi and run the installer again' 'locked launcher reinstall'
    Confirm-That ((Get-FileSha256 $agiExe) -ceq $hashBefore) 'agi.exe was not rolled back after the failed launcher swap'
    Confirm-That ((Get-FileSha256 $launcher) -ceq $launcherHashBefore) 'the launcher changed after the failed reinstall'
    Confirm-That ([Convert]::ToBase64String([IO.File]::ReadAllBytes($receiptPath)) -ceq $receiptBefore) 'the receipt changed after the failed launcher swap'
    Confirm-That ([Convert]::ToBase64String([IO.File]::ReadAllBytes($targetFile)) -ceq $targetBefore) 'agi.target changed after the failed launcher swap'
    Confirm-NoPath ($agiExe + '.old')
    foreach ($dir in @($bin, $dataBin)) {
        $left = @(Get-ChildItem -LiteralPath $dir -Filter '*.new' -Force)
        Confirm-That ($left.Count -eq 0) "a .new file remains in $dir after the rolled-back reinstall"
    }

    # 3. hook launcher contract: without agi.target the launcher fails with exit 2
    Write-Step '3. hook launcher without agi.target'
    $away = $targetFile + '.away'
    Move-Item -LiteralPath $targetFile -Destination $away
    try {
        $h = Invoke-Native $launcher @('hook', 'session-start') @{}
        Confirm-That ($h.Code -eq 2) "launcher without agi.target exited $($h.Code), want 2"
    }
    finally {
        Move-Item -LiteralPath $away -Destination $targetFile -Force
    }

    # 4. checksum mismatch
    Write-Step '4. tampered checksum'
    $tampered = Join-Path $root 'tampered'
    New-Item -ItemType Directory -Path $tampered | Out-Null
    Copy-Item -Path (Join-Path $Dist '*.zip') -Destination $tampered
    $lines = [IO.File]::ReadAllLines((Join-Path $Dist 'checksums.txt'))
    $patched = @($lines | ForEach-Object {
            if ($_ -match '_windows_amd64\.zip$') { ('0' * 64) + $_.Substring(64) } else { $_ }
        })
    [IO.File]::WriteAllText((Join-Path $tampered 'checksums.txt'), (($patched -join "`n") + "`n"), $utf8NoBom)
    $badUrl = Start-ReleaseServer $tampered 'tampered' $false
    $r = Invoke-Installer @('-Pre', '-BinDir', (Join-Path $root 'bin-bad')) $badUrl
    Confirm-That ($r.Code -ne 0) 'install with a wrong checksum succeeded'
    Confirm-OutputText $r.Output 'checksum mismatch for' 'tampered install'
    Confirm-NoPath (Join-Path $root 'bin-bad\agi.exe')

    # 5. -RequireSignature without a signer
    Write-Step '5. -RequireSignature without cosign or gh'
    $r = Invoke-Installer @('-Pre', '-RequireSignature', '-BinDir', (Join-Path $root 'bin-sig')) $preUrl
    Confirm-That ($r.Code -ne 0) '-RequireSignature install succeeded'
    if (Get-Command cosign -ErrorAction SilentlyContinue) {
        # cosign exists on this machine: it fails on the missing bundle or the unsigned snapshot.
        Confirm-That ($r.Output.Contains('nothing was installed') -or $r.Output.Contains('could not download the signature bundle')) '-RequireSignature with cosign failed for an unexpected reason'
    }
    else {
        Confirm-OutputText $r.Output '-RequireSignature was given but neither cosign (v3+) nor gh is available' '-RequireSignature'
    }
    Confirm-NoPath (Join-Path $root 'bin-sig\agi.exe')

    # 6. stable install (rewrites agi.target to the new bin dir)
    Write-Step '6. install the stable snapshot'
    $binStable = Join-Path $root 'bin-stable'
    $r = Invoke-Installer @('-BinDir', $binStable) $stableUrl
    Confirm-That ($r.Code -eq 0) "stable install exited $($r.Code)"
    $v = Invoke-Native (Join-Path $binStable 'agi.exe') @('--version') @{}
    Confirm-That ($v.Stdout -ceq $WantStable) "stable agi --version is [$($v.Stdout)], want [$WantStable]"
    $stableReceipt = [IO.File]::ReadAllText((Join-Path $binStable 'agi.receipt.json')) | ConvertFrom-Json
    Confirm-That ($stableReceipt.channel -ceq 'stable') "stable receipt channel is [$($stableReceipt.channel)]"
    Confirm-That ($stableReceipt.repo -ceq $agiRepo) "stable receipt repo is [$($stableReceipt.repo)]"

    # 9. uninstall the pre install while agi.target names the stable one: launcher stays
    Write-Step '9. uninstall the pre install, launcher owned by the stable install'
    $r = Invoke-Installer @('-Uninstall', '-BinDir', $bin) $preUrl
    Confirm-That ($r.Code -eq 0) "uninstall of the pre install exited $($r.Code)"
    Confirm-OutputText $r.Output 'left the hook launcher' 'pre uninstall'
    Confirm-Path $launcher
    Confirm-Path $targetFile
    Confirm-NoPath (Join-Path $bin 'agi.exe')
    Confirm-NoPath (Join-Path $bin 'agi.receipt.json')
    Confirm-That ((Get-UserPathCount $bin) -eq 0) 'pre uninstall left the bin dir on the user PATH'

    # 7. uninstall the stable install
    Write-Step '7. uninstall the stable install'
    $targetNow = ([IO.File]::ReadAllText($targetFile)).Trim()
    Confirm-That ($targetNow -ieq (Join-Path $binStable 'agi.exe')) "agi.target names [$targetNow], want the stable agi.exe"
    $keepData = Join-Path $root 'data\agent-config\keep.txt'
    $keepBin = Join-Path $binStable 'keep.txt'
    [IO.File]::WriteAllText($keepData, 'keep', $utf8NoBom)
    [IO.File]::WriteAllText($keepBin, 'keep', $utf8NoBom)
    $r = Invoke-Installer @('-Uninstall', '-BinDir', $binStable) $stableUrl
    Confirm-That ($r.Code -eq 0) "uninstall of the stable install exited $($r.Code)"
    Confirm-NoPath (Join-Path $binStable 'agi.exe')
    Confirm-NoPath (Join-Path $binStable 'agi.receipt.json')
    Confirm-NoPath $launcher
    Confirm-NoPath $targetFile
    Confirm-Path $keepData
    Confirm-Path $keepBin
    Confirm-Path $binStable
    Confirm-That ((Get-UserPathCount $binStable) -eq 0) 'stable uninstall left the bin dir on the user PATH'

    # 8. uninstall without a receipt
    Write-Step '8. uninstall without a receipt'
    $binNone = Join-Path $root 'bin-none'
    New-Item -ItemType Directory -Path $binNone | Out-Null
    $r = Invoke-Installer @('-Uninstall', '-BinDir', $binNone) $preUrl
    Confirm-That ($r.Code -ne 0) 'uninstall without a receipt succeeded'
    Confirm-OutputText $r.Output 'no install.ps1 receipt at' 'uninstall without a receipt'

    # 10. the documented one-liner form: install.ps1 run as a script block
    Write-Step '10. script block form'
    $binSb = Join-Path $root 'bin-sb'
    $sbPrefix = "& ([scriptblock]::Create([IO.File]::ReadAllText('$installer')))"
    $sbEnv = Get-BaseEnv $preUrl
    $r = Invoke-Native $shell @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-Command', "$sbPrefix -Pre -BinDir '$binSb'") $sbEnv
    Confirm-That ($r.Code -eq 0) "script block install exited $($r.Code)"
    $v = Invoke-Native (Join-Path $binSb 'agi.exe') @('--version') @{}
    Confirm-That ($v.Stdout -ceq $WantPre) "script block install --version is [$($v.Stdout)], want [$WantPre]"
    $r = Invoke-Native $shell @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-Command', "$sbPrefix -Uninstall -BinDir '$binSb'") $sbEnv
    Confirm-That ($r.Code -eq 0) "script block uninstall exited $($r.Code)"
    Confirm-NoPath (Join-Path $binSb 'agi.exe')

    Write-Host ''
    Write-Host "e2e: all scenarios passed ($shellName)"
}
finally {
    foreach ($p in $script:Servers) {
        if (-not $p.HasExited) { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue }
    }
    Restore-UserPathState $originalPath
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
