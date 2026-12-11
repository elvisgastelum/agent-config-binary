# Unit tier for install.ps1: pure functions only, no network, registry or install.
# Runs under pwsh (also on Linux) and Windows PowerShell 5.1:
#   pwsh -NoProfile -File tests/install-windows/unit.ps1
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$script:Failed = 0
$script:Passed = 0

# Compare as strings (case-sensitive); $null only equals $null.
function Confirm-Equal {
    param([string]$Name, $Want, $Got)
    $same = $false
    if ($null -eq $Want) {
        $same = ($null -eq $Got)
    }
    elseif ($null -ne $Got) {
        $same = ([string]$Want -ceq [string]$Got) -and (@($Got).Count -eq 1)
    }
    if ($same) {
        $script:Passed++
        Write-Host "ok   $Name"
    }
    else {
        $script:Failed++
        Write-Host "FAIL $Name"
        Write-Host "     want: [$Want]"
        Write-Host "     got:  [$Got]"
    }
}

# The block must throw (install.ps1 reports bad input by throwing).
# With $Contains the error message must contain that text too.
function Confirm-Throw {
    param([string]$Name, [scriptblock]$Block, [string[]]$Contains = @())
    $threw = $false
    try { & $Block | Out-Null } catch {
        $threw = $true
        foreach ($text in $Contains) {
            if (-not $_.Exception.Message.Contains($text)) { $threw = $false }
        }
    }
    if ($threw) {
        $script:Passed++
        Write-Host "ok   $Name"
    }
    else {
        $script:Failed++
        Write-Host "FAIL $Name (did not throw)"
    }
}

$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$installer = Join-Path $repoRoot 'install.ps1'
. $installer

# ---- semver validity
# install.sh's regex (-[0-9A-Za-z.-]+) accepts these; install.ps1 keeps parity.
foreach ($v in @('1.0.0-01', '1.0.0-alpha..1')) {
    Confirm-Equal "semver valid like install.sh: $v" $true (Test-AgiSemver $v)
}
foreach ($v in @('0.0.0', '1.0.0', '0.30.0-0', '1.2.3-alpha.1', '1.0.0-0A.is.legal', '1.0.0+build.5', '1.2.3-rc.1+build.5', '10.20.30')) {
    Confirm-Equal "semver valid: $v" $true (Test-AgiSemver $v)
}
foreach ($v in @('', '1.0', '1', '01.0.0', '1.00.0', '1.0.00', 'v1.0.0', '1.0.0-', '1.0.0+', 'a.b.c', '1.0.0 ', '1.0.0-al_pha')) {
    Confirm-Equal "semver invalid: [$v]" $false (Test-AgiSemver $v)
}

# ---- prerelease
Confirm-Equal 'prerelease: 1.0.0-rc.1' $true (Test-AgiPrerelease '1.0.0-rc.1')
Confirm-Equal 'prerelease: 0.30.0-0.snapshot+abc' $true (Test-AgiPrerelease '0.30.0-0.snapshot+abc')
Confirm-Equal 'prerelease: 1.0.0 is not' $false (Test-AgiPrerelease '1.0.0')
Confirm-Equal 'prerelease: hyphen in build metadata is not' $false (Test-AgiPrerelease '1.0.0+a-b')

# ---- Compare-AgiSemver: semver.org precedence chain
$chain = @('1.0.0-alpha', '1.0.0-alpha.1', '1.0.0-alpha.beta', '1.0.0-beta', '1.0.0-beta.2', '1.0.0-beta.11', '1.0.0-rc.1', '1.0.0')
for ($i = 0; $i -lt ($chain.Length - 1); $i++) {
    $lo = $chain[$i]
    $hi = $chain[$i + 1]
    Confirm-Equal "compare: $lo < $hi" -1 (Compare-AgiSemver $lo $hi)
    Confirm-Equal "compare: $hi > $lo" 1 (Compare-AgiSemver $hi $lo)
}
Confirm-Equal 'compare: equal' 0 (Compare-AgiSemver '1.2.3' '1.2.3')
Confirm-Equal 'compare: build metadata ignored' 0 (Compare-AgiSemver '1.0.0+a' '1.0.0+b')
Confirm-Equal 'compare: numeric not lexical' -1 (Compare-AgiSemver '1.9.0' '1.10.0')
Confirm-Equal 'compare: major wins' 1 (Compare-AgiSemver '2.0.0' '1.99.99')
Confirm-Equal 'compare: pre-release below its release (0.30.0-0.snapshot+abc < 0.30.0+snapshot.abc)' -1 (Compare-AgiSemver '0.30.0-0.snapshot+abc' '0.30.0+snapshot.abc')
Confirm-Equal 'compare: numeric identifier below alphanumeric' -1 (Compare-AgiSemver '1.0.0-1' '1.0.0-a')
Confirm-Equal 'compare: shorter identifier list is lower' -1 (Compare-AgiSemver '1.0.0-alpha' '1.0.0-alpha.0')

# ---- Select-AgiNewest
$tags = @('v0.26.5', 'v0.30.0', 'v0.31.0-rc.1', 'v0.30.1', '0.99.0', 'vfoo', 'v01.0.0', 'v0.31.0-beta.1')
Confirm-Equal 'select: stable skips pre, old, non-v and invalid' '0.30.1' (Select-AgiNewest -Tags $tags -IncludePre $false)
Confirm-Equal 'select: pre channel takes the newest pre-release' '0.31.0-rc.1' (Select-AgiNewest -Tags $tags -IncludePre $true)
Confirm-Equal 'select: only an old tag gives null' $null (Select-AgiNewest -Tags @('v0.26.5') -IncludePre $true)
Confirm-Equal 'select: only pre with stable gives null' $null (Select-AgiNewest -Tags @('v0.31.0-rc.1') -IncludePre $false)
Confirm-Equal 'select: only junk gives null' $null (Select-AgiNewest -Tags @('latest', '0.31.0') -IncludePre $true)
Confirm-Equal 'select: minimum version 0.30.0-0 is accepted' '0.30.0-0' (Select-AgiNewest -Tags @('v0.30.0-0') -IncludePre $true)
Confirm-Equal 'select: release beats its pre-release' '0.30.0' (Select-AgiNewest -Tags @('v0.30.0-0', 'v0.30.0') -IncludePre $true)

# ---- Resolve-AgiReleaseBase
Confirm-Equal 'base: https host' 'https://x' (Resolve-AgiReleaseBase 'https://x')
Confirm-Equal 'base: loopback with trailing slash stripped' 'http://127.0.0.1:8080' (Resolve-AgiReleaseBase 'http://127.0.0.1:8080/')
Confirm-Equal 'base: localhost' 'http://localhost:1' (Resolve-AgiReleaseBase 'http://localhost:1')
Confirm-Equal 'base: ipv6 loopback' 'http://[::1]:9' (Resolve-AgiReleaseBase 'http://[::1]:9')
Confirm-Throw 'base: http to a real host is refused' { Resolve-AgiReleaseBase 'http://example.com:80' }
Confirm-Throw 'base: loopback without a port is refused' { Resolve-AgiReleaseBase 'http://127.0.0.1' }
Confirm-Throw 'base: ftp is refused' { Resolve-AgiReleaseBase 'ftp://example.com' }
Confirm-Throw 'base: space is refused' { Resolve-AgiReleaseBase 'https://exa mple.com' }
Confirm-Throw 'base: quote is refused' { Resolve-AgiReleaseBase 'https://exa"mple.com' }

# ---- Get-AgiListingToken
$api = 'https://api.github.com'
Confirm-Equal 'token: GH_TOKEN wins' 'tok_a' (Get-AgiListingToken -ApiBase $api -Env @{ GH_TOKEN = 'tok_a'; GITHUB_TOKEN = 'tok_b' })
Confirm-Equal 'token: GITHUB_TOKEN fallback' 'tok_b' (Get-AgiListingToken -ApiBase $api -Env @{ GITHUB_TOKEN = 'tok_b' })
Confirm-Equal 'token: allowed punctuation' 'ghp_ab-c.d' (Get-AgiListingToken -ApiBase $api -Env @{ GH_TOKEN = 'ghp_ab-c.d' })
Confirm-Equal 'token: none set' $null (Get-AgiListingToken -ApiBase $api -Env @{})
Confirm-Equal 'token: never sent to another base' $null (Get-AgiListingToken -ApiBase 'http://127.0.0.1:1' -Env @{ GH_TOKEN = 'tok_a' })
Confirm-Equal 'token: bad characters go anonymous' $null (Get-AgiListingToken -ApiBase $api -Env @{ GH_TOKEN = 'bad token!' })

# ---- Select-AgiArch (native, registry, OS, WOW64 env, process env)
Confirm-Equal 'arch: AMD64 process env' 'amd64' (Select-AgiArch '' '' '' '' 'AMD64')
Confirm-Equal 'arch: ARM64 process env' 'arm64' (Select-AgiArch '' '' '' '' 'ARM64')
Confirm-Equal 'arch: x86 process under WOW64' 'amd64' (Select-AgiArch '' '' '' 'AMD64' 'x86')
Confirm-Equal 'arch: ARM64 emulating AMD64 via native' 'arm64' (Select-AgiArch 'ARM64' '' 'X64' '' 'AMD64')
Confirm-Equal 'arch: ARM64 emulating AMD64 via registry' 'arm64' (Select-AgiArch '' 'ARM64' 'X64' '' 'AMD64')
Confirm-Equal 'arch: OSArchitecture Arm64' 'arm64' (Select-AgiArch '' '' 'Arm64' '' 'AMD64')
Confirm-Equal 'arch: x86_64' 'amd64' (Select-AgiArch '' '' 'x86_64' '' '')
Confirm-Equal 'arch: aarch64' 'arm64' (Select-AgiArch 'aarch64' '' '' '' '')
Confirm-Throw 'arch: x86 unsupported' { Select-AgiArch '' '' '' '' 'x86' } @('unsupported architecture: x86', 'amd64 and arm64')
Confirm-Throw 'arch: all empty' { Select-AgiArch '' '' '' '' '' } @('could not detect the architecture')

# ---- Test-AgiTransientError
Confirm-Equal 'transient: sharing violation' $true (Test-AgiTransientError (New-Object System.IO.IOException('x', -2147024864)))
Confirm-Equal 'transient: lock violation' $true (Test-AgiTransientError (New-Object System.IO.IOException('x', -2147024863)))
Confirm-Equal 'transient: access denied exception' $true (Test-AgiTransientError (New-Object System.UnauthorizedAccessException('x')))
Confirm-Equal 'transient: file not found' $false (Test-AgiTransientError (New-Object System.IO.IOException('x', -2147024894)))
$innerShare = New-Object System.IO.IOException('x', -2147024864)
Confirm-Equal 'transient: wrapped sharing violation' $true (Test-AgiTransientError (New-Object System.Management.Automation.MethodInvocationException('m', $innerShare)))

# ---- Invoke-AgiRetry
$script:RetryCalls = 0
Invoke-AgiRetry {
    $script:RetryCalls++
    if ($script:RetryCalls -lt 3) { throw (New-Object System.IO.IOException('busy', -2147024864)) }
}
Confirm-Equal 'retry: transient error is retried until it passes' 3 $script:RetryCalls
$script:RetryCalls = 0
Confirm-Throw 'retry: non-transient error is rethrown at once' {
    Invoke-AgiRetry {
        $script:RetryCalls++
        throw (New-Object System.IO.IOException('gone', -2147024894))
    }
}
Confirm-Equal 'retry: non-transient error runs once' 1 $script:RetryCalls

# ---- update lock (agi.exe.updating, as self-update's acquireUpdateLock)
$lockDir = Join-Path ([IO.Path]::GetTempPath()) ('agi-unit.' + [IO.Path]::GetRandomFileName())
New-Item -ItemType Directory -Path $lockDir | Out-Null
try {
    $lock = Join-Path $lockDir 'agi.exe.updating'
    Enter-AgiUpdateLock $lock
    Confirm-Equal 'update lock: created' $true ([IO.File]::Exists($lock))
    Confirm-Throw 'update lock: a fresh lock refuses a second update' { Enter-AgiUpdateLock $lock } @('another agi update is running')
    Exit-AgiUpdateLock $lock
    Confirm-Equal 'update lock: released' $false ([IO.File]::Exists($lock))
    [IO.File]::WriteAllText($lock, '')
    [IO.File]::SetLastWriteTimeUtc($lock, [datetime]::UtcNow.AddMinutes(-11))
    Enter-AgiUpdateLock $lock
    Confirm-Equal 'update lock: a stale lock is taken over' $true (([datetime]::UtcNow - [IO.File]::GetLastWriteTimeUtc($lock)).TotalMinutes -lt 1)
    Exit-AgiUpdateLock $lock
}
finally {
    Remove-Item -LiteralPath $lockDir -Recurse -Force
}

# ---- Install-AgiFileSet (works on any OS: plain file renames)
$setDir = Join-Path ([IO.Path]::GetTempPath()) ('agi-unit.' + [IO.Path]::GetRandomFileName().Replace('.', ''))
[void](New-Item -ItemType Directory -Path (Join-Path $setDir 'src') -Force)
[void](New-Item -ItemType Directory -Path (Join-Path $setDir 'a') -Force)
[void](New-Item -ItemType Directory -Path (Join-Path $setDir 'b') -Force)
try {
    $srcA = Join-Path (Join-Path $setDir 'src') 'agi.exe'
    $srcB = Join-Path (Join-Path $setDir 'src') 'shim.exe'
    $tgtA = Join-Path (Join-Path $setDir 'a') 'agi.exe'
    $tgtB = Join-Path (Join-Path $setDir 'b') 'agi.exe'
    [IO.File]::WriteAllText($srcA, 'new-a')
    [IO.File]::WriteAllText($srcB, 'new-b')
    [IO.File]::WriteAllText($tgtA, 'old-a')
    [IO.File]::WriteAllText($tgtB, 'old-b')
    [IO.File]::WriteAllText($tgtA + '.old', 'stale')
    Install-AgiFileSet @(@($srcA, $tgtA), @($srcB, $tgtB))
    Confirm-Equal 'fileset: first target replaced' 'new-a' ([IO.File]::ReadAllText($tgtA))
    Confirm-Equal 'fileset: second target replaced' 'new-b' ([IO.File]::ReadAllText($tgtB))
    Confirm-Equal 'fileset: no .old left' 0 @(Get-ChildItem -LiteralPath (Join-Path $setDir 'a'), (Join-Path $setDir 'b') -Force | Where-Object { $_.Name -ne 'agi.exe' }).Count

    # A missing second source fails during staging, before anything is swapped;
    # the swap rollback itself is covered by e2e scenario 2c (a locked launcher).
    [IO.File]::WriteAllText($tgtA, 'keep-a')
    [IO.File]::WriteAllText($tgtB, 'keep-b')
    Confirm-Throw 'fileset: a missing source aborts' {
        Install-AgiFileSet @(@($srcA, $tgtA), @((Join-Path (Join-Path $setDir 'src') 'missing.exe'), $tgtB))
    } @('could not write to')
    Confirm-Equal 'fileset: abort keeps the first target' 'keep-a' ([IO.File]::ReadAllText($tgtA))
    Confirm-Equal 'fileset: abort keeps the second target' 'keep-b' ([IO.File]::ReadAllText($tgtB))
    Confirm-Equal 'fileset: abort leaves no .new' 0 @(Get-ChildItem -LiteralPath (Join-Path $setDir 'a'), (Join-Path $setDir 'b') -Force | Where-Object { $_.Name -ne 'agi.exe' }).Count
}
finally {
    Remove-Item -LiteralPath $setDir -Recurse -Force -ErrorAction SilentlyContinue
}

# ---- asset and URL
Confirm-Equal 'asset name amd64' 'agent-config_0.30.0_windows_amd64.zip' (Get-AgiAssetName -Version '0.30.0' -Arch 'amd64')
Confirm-Equal 'asset name arm64 pre' 'agent-config_0.30.0-0.snapshot+abc_windows_arm64.zip' (Get-AgiAssetName -Version '0.30.0-0.snapshot+abc' -Arch 'arm64')
Confirm-Equal 'download url' 'https://github.com/elvisgastelum/agent-config/releases/download/v0.30.0/checksums.txt' (Get-AgiDownloadUrl -WebBase 'https://github.com' -Repo 'elvisgastelum/agent-config' -Version '0.30.0' -File 'checksums.txt')
Confirm-Equal 'download url on a test base' 'http://127.0.0.1:5/elvisgastelum/agent-config-binary/releases/download/v0.30.0-0/a.zip' (Get-AgiDownloadUrl -WebBase 'http://127.0.0.1:5' -Repo 'elvisgastelum/agent-config-binary' -Version '0.30.0-0' -File 'a.zip')

# ---- Get-AgiChecksum
$asset = 'agent-config_0.30.0_windows_amd64.zip'
$hA = ('a' * 64)
$hB = ('b' * 64)
$hC = ('0123456789abcdef' * 4)
$text = (@("$hB  agent-config_0.30.0_linux_amd64.tar.gz", "$hA  $asset", "$hB  $asset.sig") -join "`n") + "`n"
Confirm-Equal 'checksum: finds the entry' $hA (Get-AgiChecksum -ChecksumsText $text -Asset $asset)
Confirm-Equal 'checksum: star name form' $hC (Get-AgiChecksum -ChecksumsText "$hC  *$asset`n" -Asset $asset)
Confirm-Equal 'checksum: uppercase hex is lowercased' $hC (Get-AgiChecksum -ChecksumsText ("$hC".ToUpperInvariant() + "  $asset`n") -Asset $asset)
Confirm-Equal 'checksum: CRLF text' $hA (Get-AgiChecksum -ChecksumsText "$hA  $asset`r`n$hB  other.zip`r`n" -Asset $asset)
Confirm-Throw 'checksum: missing entry' { Get-AgiChecksum -ChecksumsText "$hB  other.zip`n" -Asset $asset }
Confirm-Throw 'checksum: empty text' { Get-AgiChecksum -ChecksumsText '' -Asset $asset }
Confirm-Throw 'checksum: duplicate entry' { Get-AgiChecksum -ChecksumsText "$hA  $asset`n$hB  $asset`n" -Asset $asset }
Confirm-Throw 'checksum: short hash' { Get-AgiChecksum -ChecksumsText ('a' * 63 + "  $asset`n") -Asset $asset }
Confirm-Throw 'checksum: non-hex hash' { Get-AgiChecksum -ChecksumsText ('g' * 64 + "  $asset`n") -Asset $asset }

# ---- Format-AgiReceipt
$when = New-Object DateTime -ArgumentList 2026, 1, 2, 3, 4, 5, ([DateTimeKind]::Utc)
$wantReceipt = (@(
        '{',
        '  "schema": 1,',
        '  "method": "install.ps1",',
        '  "channel": "stable",',
        '  "version": "0.30.0",',
        '  "repo": "elvisgastelum/agent-config",',
        '  "asset": "agent-config_0.30.0_windows_amd64.zip",',
        "  `"sha256`": `"$hA`",",
        '  "signature": "cosign",',
        '  "installed_at": "2026-01-02T03:04:05Z"',
        '}'
    ) -join "`n") + "`n"
Confirm-Equal 'receipt: exact text' $wantReceipt (Format-AgiReceipt -Channel 'stable' -Version '0.30.0' -Repo 'elvisgastelum/agent-config' -Asset 'agent-config_0.30.0_windows_amd64.zip' -Sha256 $hA -Signature 'cosign' -InstalledAt $when)
$wantEscaped = $wantReceipt.Replace('"asset": "agent-config_0.30.0_windows_amd64.zip"', '"asset": "a\"b\\c.zip"')
Confirm-Equal 'receipt: quote and backslash are JSON-escaped' $wantEscaped (Format-AgiReceipt -Channel 'stable' -Version '0.30.0' -Repo 'elvisgastelum/agent-config' -Asset 'a"b\c.zip' -Sha256 $hA -Signature 'cosign' -InstalledAt $when)

# ---- Format-AgiTarget / Read-AgiTarget
$exe = 'C:\Users\Jane Doe\.local\bin\agi.exe'
$bom = [string][char]0xFEFF
Confirm-Equal 'target: format adds one LF' ($exe + "`n") (Format-AgiTarget -AgiPath $exe)
Confirm-Equal 'target: round trip' $exe (Read-AgiTarget -Content (Format-AgiTarget -AgiPath $exe))
Confirm-Equal 'target: BOM and CRLF accepted' $exe (Read-AgiTarget -Content ($bom + $exe + "`r`n"))
Confirm-Equal 'target: no trailing newline accepted' $exe (Read-AgiTarget -Content $exe)
Confirm-Equal 'target: two lines' $null (Read-AgiTarget -Content ($exe + "`n" + $exe + "`n"))
Confirm-Equal 'target: relative path' $null (Read-AgiTarget -Content "bin\agi.exe`n")
Confirm-Equal 'target: empty' $null (Read-AgiTarget -Content '')
Confirm-Equal 'target: only a newline' $null (Read-AgiTarget -Content "`n")

# ---- Test-AgiAbsolutePath
foreach ($p in @('C:\x', 'c:/x', 'D:\Users\Jane Doe', '\\srv\share', '\\srv\share\dir')) {
    Confirm-Equal "absolute: $p" $true (Test-AgiAbsolutePath $p)
}
foreach ($p in @('x\y', '\x', 'C:x', '', 'bin', '.\x', '\\srv')) {
    Confirm-Equal "not absolute: [$p]" $false (Test-AgiAbsolutePath $p)
}

# ---- Resolve-AgiBinDir / Resolve-AgiDataDir
$envUser = @{ USERPROFILE = 'C:\Users\Jane Doe' }
Confirm-Equal 'bindir: default from USERPROFILE' 'C:\Users\Jane Doe\.local\bin' (Resolve-AgiBinDir -Dir '' -Env $envUser)
Confirm-Equal 'bindir: spaces allowed' 'C:\Program Files\agi bin' (Resolve-AgiBinDir -Dir 'C:\Program Files\agi bin' -Env $envUser)
Confirm-Equal 'bindir: trailing backslash stripped' 'C:\tools\bin' (Resolve-AgiBinDir -Dir 'C:\tools\bin\' -Env $envUser)
Confirm-Equal 'bindir: drive root kept' 'C:\' (Resolve-AgiBinDir -Dir 'C:\' -Env $envUser)
Confirm-Equal 'bindir: UNC path' '\\srv\share\bin' (Resolve-AgiBinDir -Dir '\\srv\share\bin' -Env $envUser)
Confirm-Throw 'bindir: relative refused' { Resolve-AgiBinDir -Dir 'bin' -Env $envUser }
Confirm-Throw 'bindir: no USERPROFILE and no dir' { Resolve-AgiBinDir -Dir '' -Env @{ USERPROFILE = '' } }
foreach ($bad in @('C:\a;b', 'C:\a"b', 'C:\a*b', 'C:\a?b', 'C:\a[b', 'C:\a]b', 'C:\a<b', 'C:\a>b', 'C:\a|b')) {
    Confirm-Throw "bindir: refuses $bad" { Resolve-AgiBinDir -Dir $bad -Env $envUser }
}
Confirm-Equal 'datadir: XDG_DATA_HOME wins' 'D:\xdg\agent-config' (Resolve-AgiDataDir -Env @{ XDG_DATA_HOME = 'D:\xdg'; USERPROFILE = 'C:\Users\Jane Doe' })
Confirm-Equal 'datadir: empty XDG_DATA_HOME falls back' 'C:\Users\Jane Doe\.local\share\agent-config' (Resolve-AgiDataDir -Env @{ XDG_DATA_HOME = ''; USERPROFILE = 'C:\Users\Jane Doe' })
Confirm-Equal 'datadir: unset XDG_DATA_HOME falls back' 'C:\Users\Jane Doe\.local\share\agent-config' (Resolve-AgiDataDir -Env @{ USERPROFILE = 'C:\Users\Jane Doe' })

# ---- PATH helpers
Confirm-Equal 'path: present with other case and trailing backslash' $true (Test-AgiPathEntry -PathValue 'C:\a;C:\TOOLS\BIN\;C:\b' -Dir 'c:\tools\bin')
Confirm-Equal 'path: absent' $false (Test-AgiPathEntry -PathValue 'C:\a;C:\b' -Dir 'C:\tools\bin')
Confirm-Equal 'path: empty value' $false (Test-AgiPathEntry -PathValue '' -Dir 'C:\tools\bin')
Confirm-Equal 'path add: no duplicate (case, trailing backslash)' 'C:\a;C:\Tools\Bin\' (Add-AgiPathEntry -PathValue 'C:\a;C:\Tools\Bin\' -Dir 'c:\tools\bin')
Confirm-Equal 'path add: append' 'C:\a;C:\b;C:\new' (Add-AgiPathEntry -PathValue 'C:\a;C:\b' -Dir 'C:\new')
Confirm-Equal 'path add: to empty has no leading semicolon' 'C:\new' (Add-AgiPathEntry -PathValue '' -Dir 'C:\new')
Confirm-Equal 'path remove: every equal entry, order kept' 'C:\a;C:\b;C:\c' (Remove-AgiPathEntry -PathValue 'C:\a;C:\bin;C:\b;c:\BIN\;C:\c' -Dir 'C:\bin')
Confirm-Equal 'path remove: absent leaves the value' 'C:\a;C:\b' (Remove-AgiPathEntry -PathValue 'C:\a;C:\b' -Dir 'C:\bin')
Confirm-Equal 'path remove: last entry' '' (Remove-AgiPathEntry -PathValue 'C:\bin' -Dir 'C:\bin')

$savedVar = $env:AGI_UNIT_TOOLS
$env:AGI_UNIT_TOOLS = 'C:\Tools'
try {
    Confirm-Equal 'path: %VAR% entry is expanded for the test' $true (Test-AgiPathEntry -PathValue 'C:\a;%AGI_UNIT_TOOLS%\bin' -Dir 'c:\tools\bin')
    Confirm-Equal 'path add: %VAR% entry counts as present' 'C:\a;%AGI_UNIT_TOOLS%\bin' (Add-AgiPathEntry -PathValue 'C:\a;%AGI_UNIT_TOOLS%\bin' -Dir 'C:\tools\bin')
    Confirm-Equal 'path remove: %VAR% entry is removed' 'C:\a' (Remove-AgiPathEntry -PathValue 'C:\a;%AGI_UNIT_TOOLS%\bin' -Dir 'C:\tools\bin')
}
finally {
    $env:AGI_UNIT_TOOLS = $savedVar
}

# ---- Write-AgiTextFile replaces an existing file (receipt and agi.target on reinstall)
$wtDir = Join-Path ([IO.Path]::GetTempPath()) ('agi-unit.' + [IO.Path]::GetRandomFileName())
New-Item -ItemType Directory -Path $wtDir | Out-Null
try {
    $wtFile = Join-Path $wtDir 'agi.target'
    Write-AgiTextFile -Path $wtFile -Text "first`n" -FailureMessage 'write failed'
    Write-AgiTextFile -Path $wtFile -Text "second`n" -FailureMessage 'write failed'
    Confirm-Equal 'write text file: replaces existing' "second`n" ([IO.File]::ReadAllText($wtFile))
    Confirm-Equal 'write text file: no BOM' 's' ([string][char]([IO.File]::ReadAllBytes($wtFile)[0]))
    Confirm-Equal 'write text file: no temp left' 1 @(Get-ChildItem -LiteralPath $wtDir -Force).Count
}
finally {
    Remove-Item -LiteralPath $wtDir -Recurse -Force
}

# ---- TypeScript hand-off helpers
Confirm-Equal 'shell path: git bash drive path' 'C:\Users\me\.local\share\agent-config' (ConvertFrom-AgiShellPath '/c/Users/me/.local/share/agent-config')
Confirm-Equal 'shell path: bare drive' 'D:\' (ConvertFrom-AgiShellPath '/d')
Confirm-Equal 'shell path: drive path kept' 'C:\x\y' (ConvertFrom-AgiShellPath 'C:/x/y')
Confirm-Equal 'shell path: unc kept' '\\srv\share\x' (ConvertFrom-AgiShellPath '\\srv\share\x')
Confirm-Equal 'shell path: posix path' $null (ConvertFrom-AgiShellPath '/tmp/x')
Confirm-Equal 'shell path: relative' $null (ConvertFrom-AgiShellPath 'x/y')
Confirm-Equal 'shell path: empty' $null (ConvertFrom-AgiShellPath '')

$wrapperText = "#!/bin/sh`nexport AGENT_CONFIG_HOME='/c/Users/me/.local/share/agent-config'`nexport AGENT_CONFIG_BIN_DIR='/c/Users/me/.local/bin'`nexec node '/c/Users/me/.local/share/agent-config/dist/cli.mjs' `"`$@`"`n"
$w = Read-AgiTsWrapper $wrapperText 'D:\elsewhere'
Confirm-Equal 'wrapper: home' 'C:\Users\me\.local\share\agent-config' $w.Home
Confirm-Equal 'wrapper: bin' 'C:\Users\me\.local\bin' $w.Bin
$w = Read-AgiTsWrapper ($wrapperText.Replace("export AGENT_CONFIG_BIN_DIR='/c/Users/me/.local/bin'`n", '').Replace("`n", "`r`n")) 'D:\elsewhere'
Confirm-Equal 'wrapper: CRLF, bin defaults to its directory' 'D:\elsewhere' $w.Bin
Confirm-Equal 'wrapper: no shebang' $null (Read-AgiTsWrapper ('#!/bin/bash' + $wrapperText.Substring(9)) 'D:\x')
Confirm-Equal 'wrapper: no cli.mjs' $null (Read-AgiTsWrapper $wrapperText.Replace('dist/cli.mjs', 'x.js') 'D:\x')
Confirm-Equal 'wrapper: relative home' $null (Read-AgiTsWrapper $wrapperText.Replace("HOME='/c/Users/me/.local/share/agent-config'", "HOME='rel'") 'D:\x')
Confirm-Equal 'wrapper: empty' $null (Read-AgiTsWrapper '' 'D:\x')

Confirm-Equal 'partial: checkout left' $true (Test-AgiHandoffPartial "x`nerror: the TypeScript checkout and wrappers were left: dirty`n")
Confirm-Equal 'partial: could not remove' $true (Test-AgiHandoffPartial "error: could not remove C:\x`n")
Confirm-Equal 'partial: finish-upgrade failed wins' $false (Test-AgiHandoffPartial "error: finish-upgrade failed: x`nerror: could not remove C:\x`n")
Confirm-Equal 'partial: other error' $false (Test-AgiHandoffPartial "error: something`n")

# Wrapper backup and restore (plain files; works on any OS).
$wrapDir = Join-Path ([IO.Path]::GetTempPath()) ('agi-unit.' + [IO.Path]::GetRandomFileName().Replace('.', ''))
[void](New-Item -ItemType Directory -Path (Join-Path $wrapDir 'bin') -Force)
[void](New-Item -ItemType Directory -Path (Join-Path $wrapDir 'tmp') -Force)
try {
    $wbin = Join-Path $wrapDir 'bin'
    [IO.File]::WriteAllText((Join-Path $wbin 'agent-config'), 'wrapper-a')
    [IO.File]::WriteAllText((Join-Path $wbin 'agi'), 'wrapper-agi')
    $saved = Backup-AgiWrapperSet @($wbin, $wbin) (Join-Path $wrapDir 'tmp')
    Confirm-Equal 'wrappers: two saved, the directory once' 2 @($saved).Count
    Remove-Item -LiteralPath (Join-Path $wbin 'agent-config')
    [IO.File]::WriteAllText((Join-Path $wbin 'agi'), 'changed')
    Restore-AgiWrapperSet $saved
    Confirm-Equal 'wrappers: a removed one comes back' 'wrapper-a' ([IO.File]::ReadAllText((Join-Path $wbin 'agent-config')))
    Confirm-Equal 'wrappers: an existing one is not overwritten' 'changed' ([IO.File]::ReadAllText((Join-Path $wbin 'agi')))
}
finally {
    Remove-Item -LiteralPath $wrapDir -Recurse -Force -ErrorAction SilentlyContinue
}

# Find-AgiTsInstall needs drive paths, so it runs on Windows only.
if ($env:OS -eq 'Windows_NT') {
    $findDir = Join-Path ([IO.Path]::GetTempPath()) ('agi-unit.' + [IO.Path]::GetRandomFileName().Replace('.', ''))
    try {
        $fakeProfile = Join-Path $findDir 'profile'
        $findEnv = @{ USERPROFILE = $fakeProfile }
        $t = Find-AgiTsInstall '' $findEnv
        Confirm-Equal 'find: nothing' $false $t.Found
        Confirm-Equal 'find: default bin' ($fakeProfile + '\.local\bin') $t.Bin
        $defHome = $fakeProfile + '\.local\share\agent-config'
        [void](New-Item -ItemType Directory -Path ($defHome + '\dist') -Force)
        [IO.File]::WriteAllText($defHome + '\dist\cli.mjs', '')
        $t = Find-AgiTsInstall '' $findEnv
        Confirm-Equal 'find: default checkout' $true $t.Found
        Confirm-Equal 'find: default checkout home' $defHome $t.Home

        # A wrapper on PATH with a Git Bash path to a custom checkout wins.
        $custom = Join-Path $findDir 'ts home'
        $customBin = Join-Path $findDir 'tsbin'
        [void](New-Item -ItemType Directory -Path ($custom + '\dist') -Force)
        [void](New-Item -ItemType Directory -Path $customBin -Force)
        [IO.File]::WriteAllText($custom + '\dist\cli.mjs', '')
        $posix = '/' + $custom.Substring(0, 1).ToLowerInvariant() + $custom.Substring(2).Replace('\', '/')
        $text = "#!/bin/sh`nexport AGENT_CONFIG_HOME='$posix'`nexec node '$posix/dist/cli.mjs' `"`$@`"`n"
        [IO.File]::WriteAllText((Join-Path $customBin 'model-ladder'), $text)
        $t = Find-AgiTsInstall ('C:\nowhere;' + $customBin) $findEnv
        Confirm-Equal 'find: wrapper on PATH' $true $t.Found
        Confirm-Equal 'find: wrapper home' (Get-AgiNormalPath $custom) (Get-AgiNormalPath $t.Home)
        Confirm-Equal 'find: wrapper bin' $customBin $t.Bin
    }
    finally {
        Remove-Item -LiteralPath $findDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}

# ---- static checks on install.ps1
$bytes = [IO.File]::ReadAllBytes($installer)
$badBytes = 0
foreach ($b in $bytes) {
    if (-not ($b -eq 9 -or $b -eq 10 -or ($b -ge 32 -and $b -le 126))) { $badBytes++ }
}
Confirm-Equal 'install.ps1: only ASCII, no CR' 0 $badBytes
Confirm-Equal 'install.ps1: no BOM' $false (@($bytes).Count -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF)
# Code, not comments or usage text: no Invoke-Expression/iex command and no
# ScriptBlock.Create call anywhere in install.ps1's syntax tree.
$parseErrors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($installer, [ref]$null, [ref]$parseErrors)
Confirm-Equal 'install.ps1: parses' 0 @($parseErrors).Count
$iexCalls = @($ast.FindAll({
            param($n)
            ($n -is [System.Management.Automation.Language.CommandAst]) -and
            (@('iex', 'invoke-expression') -contains ([string]$n.GetCommandName()).ToLowerInvariant())
        }, $true))
Confirm-Equal 'install.ps1: no Invoke-Expression or iex' 0 $iexCalls.Count
$createCalls = @($ast.FindAll({
            param($n)
            ($n -is [System.Management.Automation.Language.InvokeMemberExpressionAst]) -and
            ($n.Member.Extent.Text -eq 'Create') -and ($n.Expression.Extent.Text -match '(?i)scriptblock')
        }, $true))
Confirm-Equal 'install.ps1: no [scriptblock]::Create' 0 $createCalls.Count

# ---- Resolve-AgiVersion (the tag listing is mocked per repo)
$agiRepoName = 'elvisgastelum/agent-config'
$legacyRepoName = 'elvisgastelum/agent-config-binary'
Confirm-Equal 'resolve: repo constant' $agiRepoName $script:AgiRepo
Confirm-Equal 'resolve: legacy repo constant' $legacyRepoName $script:AgiLegacyPreRepo
$script:FakeTags = @{}
function Get-AgiReleaseTag {
    param([string]$ApiBase, [string]$Repo, [string]$Token)
    $null = $ApiBase, $Token # same signature as the real function; the mock only keys on $Repo
    return (, @($script:FakeTags[$Repo]))
}
function Resolve-Fake {
    param([string[]]$Main, [string[]]$Legacy, [string]$Pin = '', [bool]$Pre = $false)
    $script:FakeTags = @{ $agiRepoName = $Main; $legacyRepoName = $Legacy }
    $r = Resolve-AgiVersion -Pin $Pin -Pre $Pre -ApiBase 'http://127.0.0.1:1' -Token ''
    return "$($r.Version)|$($r.Repo)|$($r.Channel)"
}
Confirm-Equal 'resolve: pre newer on agent-config wins' "0.31.0-rc.2|$agiRepoName|pre" (Resolve-Fake -Main @('v0.31.0-rc.2', 'v0.30.0') -Legacy @('v0.31.0-rc.1') -Pre $true)
Confirm-Equal 'resolve: pre newer on legacy wins' "0.31.0-rc.3|$legacyRepoName|pre" (Resolve-Fake -Main @('v0.31.0-rc.2', 'v0.30.0') -Legacy @('v0.31.0-rc.3') -Pre $true)
Confirm-Equal 'resolve: pre tie goes to agent-config' "0.31.0-rc.1|$agiRepoName|pre" (Resolve-Fake -Main @('v0.31.0-rc.1') -Legacy @('v0.31.0-rc.1') -Pre $true)
Confirm-Equal 'resolve: pre with an empty agent-config uses legacy' "0.31.0-rc.1|$legacyRepoName|pre" (Resolve-Fake -Main @('v0.26.5') -Legacy @('v0.31.0-rc.1') -Pre $true)
Confirm-Equal 'resolve: pre falls back to the stable on agent-config' "0.30.0|$agiRepoName|pre" (Resolve-Fake -Main @('v0.30.0') -Legacy @() -Pre $true)
Confirm-Equal 'resolve: stable ignores a newer pre-release' "0.30.0|$agiRepoName|stable" (Resolve-Fake -Main @('v0.31.0-rc.2', 'v0.30.0') -Legacy @('v0.32.0-rc.1'))
Confirm-Throw 'resolve: stable with only pre-releases fails' { Resolve-Fake -Main @('v0.31.0-rc.2') -Legacy @() } @('no stable agi release')
Confirm-Throw 'resolve: nothing anywhere fails' { Resolve-Fake -Main @('v0.26.5') -Legacy @() -Pre $true } @('no agi release found in', $agiRepoName, $legacyRepoName)
Confirm-Equal 'resolve: pinned pre only on agent-config' "0.31.0-rc.2|$agiRepoName|pre" (Resolve-Fake -Main @('v0.31.0-rc.2') -Legacy @('v0.31.0-rc.1') -Pin '0.31.0-rc.2')
Confirm-Equal 'resolve: pinned pre only on legacy' "0.31.0-rc.1|$legacyRepoName|pre" (Resolve-Fake -Main @('v0.31.0-rc.2') -Legacy @('v0.31.0-rc.1') -Pin 'v0.31.0-rc.1')
Confirm-Equal 'resolve: pinned pre on both uses agent-config' "0.31.0-rc.1|$agiRepoName|pre" (Resolve-Fake -Main @('v0.31.0-rc.1') -Legacy @('v0.31.0-rc.1') -Pin '0.31.0-rc.1')
Confirm-Equal 'resolve: pinned pre on neither uses agent-config' "0.31.0-rc.9|$agiRepoName|pre" (Resolve-Fake -Main @() -Legacy @() -Pin '0.31.0-rc.9')
Confirm-Equal 'resolve: pinned stable uses agent-config' "0.30.1|$agiRepoName|stable" (Resolve-Fake -Main @() -Legacy @() -Pin '0.30.1')
Confirm-Equal 'resolve: pinned stable with -Pre keeps the pre channel' "0.30.1|$agiRepoName|pre" (Resolve-Fake -Main @() -Legacy @() -Pin '0.30.1' -Pre $true)

Write-Host ''
Write-Host "unit: $($script:Passed) passed, $($script:Failed) failed"
if ($script:Failed -gt 0) { exit 1 }
exit 0
