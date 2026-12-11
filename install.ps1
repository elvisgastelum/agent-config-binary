# install.ps1: install a verified agi (agent-config) on Windows.
#
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1)))
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1))) -Pre
#   powershell -NoProfile -ExecutionPolicy Bypass -File install.ps1 -Pre
#
# Port of install.sh for Windows PowerShell 5.1 and PowerShell 7+. It needs no
# admin rights and never evaluates downloaded content. The checksum is always
# verified; the signature is verified when cosign (v3+) or gh is available,
# otherwise a warning says only the checksum was checked. Any failed check
# aborts with nothing installed. See docs/install.md and docs/windows.md.
param(
    [switch]$Pre,
    [string]$Version,
    [string]$BinDir,
    [switch]$RequireSignature,
    [switch]$DryRun,
    [switch]$Uninstall,
    [switch]$Help
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

# Release sources (docs/release.md) and signing identities (docs/verify.md).
$script:AgiRepo = 'elvisgastelum/agent-config'
# Pre-cutover pre-releases: archived, still listed by -Pre so it keeps working
# until the first pre-release lands on AgiRepo.
$script:AgiLegacyPreRepo = 'elvisgastelum/agent-config-binary'
$script:AgiOidcIssuer = 'https://token.actions.githubusercontent.com'
$script:AgiIdentitySuffix = '/.github/workflows/release.yml@refs/heads/main'
# Go releases start at 0.30.0 (0.30.0-0 is the lowest semver of it, so its
# pre-releases count); older agent-config tags are the TypeScript CLI.
$script:AgiMinVersion = '0.30.0-0'
$script:AgiReceiptName = 'agi.receipt.json'
$script:AgiAllowHttp = $false
# Set by the hand-off: it ran, and it left part of the TypeScript install.
$script:AgiHandedOff = $false
$script:AgiHandoffPartial = $false

# ---- messages (install.sh log, warn, die) ----------------------------------

function Write-AgiLog {
    param([string]$Message)
    [Console]::Error.WriteLine("install.ps1: $Message")
}

function Write-AgiWarning {
    param([string]$Message)
    [Console]::Error.WriteLine("install.ps1: warning: $Message")
}

# Stop-AgiInstall is die: it throws a marked exception that Invoke-AgiInstall
# turns into one error line and exit code 1.
function Stop-AgiInstall {
    param([string]$Message)
    $ex = New-Object System.Exception($Message)
    $ex.Data['AgiDie'] = $true
    throw $ex
}

function Write-AgiUsage {
    $text = @'
Usage: install.ps1 [options]

Install agi from GitHub releases into a per-user directory, with a hook
launcher for the agi hooks. It needs no admin rights.

Run it in one of two ways:
  & ([scriptblock]::Create((irm https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.ps1))) [options]
  powershell -NoProfile -ExecutionPolicy Bypass -File install.ps1 [options]

Options:
  -Pre                  Install the newest release, pre-releases included.
  -Version <v>          Install exactly this version (also: AGI_VERSION).
  -BinDir <dir>         Install into <dir> (also: AGENT_CONFIG_BIN_DIR;
                        default: %USERPROFILE%\.local\bin).
  -RequireSignature     Fail unless cosign or gh verifies the signature.
  -DryRun               Show what would be installed; change nothing.
  -Uninstall            Remove agi, the hook launcher and the install receipt.
  -Help                 Show this help.

Other environment variables: GH_TOKEN or GITHUB_TOKEN (raises the GitHub API
rate limit for the release listing), XDG_DATA_HOME (data directory, default
%USERPROFILE%\.local\share), AGI_RELEASE_BASE_URL (tests only).
'@
    [Console]::Out.WriteLine($text)
}

# ---- version handling (install.sh valid_version, semver_cmp, newest) -------

# Test-AgiSemver accepts semver without a leading v: x.y.z[-pre][+build].
function Test-AgiSemver {
    param([string]$v)
    if ([string]::IsNullOrEmpty($v)) { return $false }
    return [bool]($v -cmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?\z')
}

function Test-AgiPrerelease {
    param([string]$v)
    $core = $v.Split('+')[0]
    return $core.Contains('-')
}

# Compare-AgiNumeric compares two digit strings of any length.
function Compare-AgiNumeric {
    param([string]$x, [string]$y)
    $x = $x.TrimStart('0')
    $y = $y.TrimStart('0')
    if ($x.Length -ne $y.Length) {
        if ($x.Length -lt $y.Length) { return -1 }
        return 1
    }
    $c = [string]::CompareOrdinal($x, $y)
    if ($c -lt 0) { return -1 }
    if ($c -gt 0) { return 1 }
    return 0
}

# Compare-AgiIdentifier compares two pre-release identifiers: numeric ones are
# lower than alphanumeric ones, the rest compare bytewise.
function Compare-AgiIdentifier {
    param([string]$x, [string]$y)
    $xn = $x -cmatch '^[0-9]+$'
    $yn = $y -cmatch '^[0-9]+$'
    if ($xn -and $yn) { return (Compare-AgiNumeric $x $y) }
    if ($xn) { return -1 }
    if ($yn) { return 1 }
    $c = [string]::CompareOrdinal($x, $y)
    if ($c -lt 0) { return -1 }
    if ($c -gt 0) { return 1 }
    return 0
}

# Compare-AgiSemver returns -1, 0 or 1 comparing $a with $b by semver
# precedence; build metadata is ignored.
function Compare-AgiSemver {
    param([string]$a, [string]$b)
    $a = $a.Split('+')[0]
    $b = $b.Split('+')[0]
    $pa = ''
    $pb = ''
    $i = $a.IndexOf('-')
    if ($i -ge 0) { $pa = $a.Substring($i + 1); $a = $a.Substring(0, $i) }
    $i = $b.IndexOf('-')
    if ($i -ge 0) { $pb = $b.Substring($i + 1); $b = $b.Substring(0, $i) }
    $xa = $a.Split('.')
    $xb = $b.Split('.')
    for ($k = 0; $k -lt 3; $k++) {
        $p = ''
        if ($k -lt $xa.Length) { $p = $xa[$k] }
        $q = ''
        if ($k -lt $xb.Length) { $q = $xb[$k] }
        $c = Compare-AgiNumeric $p $q
        if ($c -ne 0) { return $c }
    }
    if ($pa -eq '' -and $pb -eq '') { return 0 }
    if ($pa -eq '') { return 1 }
    if ($pb -eq '') { return -1 }
    $ia = $pa.Split('.')
    $ib = $pb.Split('.')
    $n = [Math]::Min($ia.Length, $ib.Length)
    for ($k = 0; $k -lt $n; $k++) {
        $c = Compare-AgiIdentifier $ia[$k] $ib[$k]
        if ($c -ne 0) { return $c }
    }
    if ($ia.Length -lt $ib.Length) { return -1 }
    if ($ia.Length -gt $ib.Length) { return 1 }
    return 0
}

# Select-AgiNewest returns the highest version (without the leading v) among
# the tags that is at least the minimum, keeping pre-releases only when
# $IncludePre; it returns $null when none qualifies.
function Select-AgiNewest {
    param([string[]]$Tags, [bool]$IncludePre)
    $best = $null
    foreach ($tag in @($Tags)) {
        if ([string]::IsNullOrEmpty($tag)) { continue }
        if (-not $tag.StartsWith('v', [StringComparison]::Ordinal)) { continue }
        $v = $tag.Substring(1)
        if (-not (Test-AgiSemver $v)) { continue }
        if ((-not $IncludePre) -and (Test-AgiPrerelease $v)) { continue }
        if ((Compare-AgiSemver $v $script:AgiMinVersion) -lt 0) { continue }
        if (($null -eq $best) -or ((Compare-AgiSemver $v $best) -gt 0)) { $best = $v }
    }
    return $best
}

# ---- sources and names (install.sh set_base, auth_header) ------------------

# Test-AgiLoopbackUrl is true for the loopback http URLs a test server uses.
function Test-AgiLoopbackUrl {
    param([string]$Url)
    foreach ($prefix in @('http://127.0.0.1:', 'http://localhost:', 'http://[::1]:')) {
        if ($Url.StartsWith($prefix, [StringComparison]::Ordinal)) { return $true }
    }
    return $false
}

# Resolve-AgiReleaseBase validates AGI_RELEASE_BASE_URL (test only) and
# returns it without a trailing slash.
function Resolve-AgiReleaseBase {
    param([string]$Url)
    $base = $Url
    if ($null -eq $base) { $base = '' }
    if ($base.EndsWith('/', [StringComparison]::Ordinal)) { $base = $base.Substring(0, $base.Length - 1) }
    $isHttps = $base.StartsWith('https://', [StringComparison]::Ordinal)
    if (-not ($isHttps -or (Test-AgiLoopbackUrl $base))) {
        Stop-AgiInstall 'AGI_RELEASE_BASE_URL must be https:// or a loopback http:// URL with a port'
    }
    if (-not ($base -cmatch '^[][A-Za-z0-9:/._-]*\z')) {
        Stop-AgiInstall 'AGI_RELEASE_BASE_URL has unexpected characters'
    }
    return $base
}

# Test-AgiUrlAllowed refuses every URL that is not https, except a loopback
# http URL when AGI_RELEASE_BASE_URL is set.
function Test-AgiUrlAllowed {
    param([string]$Url)
    if ($Url.StartsWith('https://', [StringComparison]::Ordinal)) { return $true }
    return ($script:AgiAllowHttp -and (Test-AgiLoopbackUrl $Url))
}

# Get-AgiListingToken returns GH_TOKEN, else GITHUB_TOKEN, only for the GitHub
# API; it returns $null for no token or a token with unexpected characters.
function Get-AgiListingToken {
    param([string]$ApiBase, [hashtable]$Env)
    if ($ApiBase -ne 'https://api.github.com') { return $null }
    $token = $Env['GH_TOKEN']
    if ([string]::IsNullOrEmpty($token)) { $token = $Env['GITHUB_TOKEN'] }
    if ([string]::IsNullOrEmpty($token)) { return $null }
    if (-not ($token -cmatch '^[A-Za-z0-9_.-]+\z')) {
        Write-AgiWarning 'GH_TOKEN/GITHUB_TOKEN has unexpected characters; listing releases without it'
        return $null
    }
    return $token
}

function Get-AgiAssetName {
    param([string]$Version, [string]$Arch)
    return "agent-config_${Version}_windows_${Arch}.zip"
}

function Get-AgiDownloadUrl {
    param([string]$WebBase, [string]$Repo, [string]$Version, [string]$File)
    return "$WebBase/$Repo/releases/download/v$Version/$File"
}

# Select-AgiArch maps the first non-empty architecture name, in the order the
# parameters are listed (native first), to the asset architecture. Pure.
function Select-AgiArch {
    param(
        [string]$NativeMachine, [string]$MachineEnvArch, [string]$OSArchitecture,
        [string]$ProcessorArchiteW6432, [string]$ProcessorArchitecture
    )
    $name = ''
    foreach ($candidate in @($NativeMachine, $MachineEnvArch, $OSArchitecture, $ProcessorArchiteW6432, $ProcessorArchitecture)) {
        if (-not [string]::IsNullOrEmpty($candidate)) {
            $name = $candidate
            break
        }
    }
    if ($name -eq '') {
        Stop-AgiInstall 'could not detect the architecture (install.ps1 supports amd64 and arm64)'
    }
    $n = $name.ToLowerInvariant()
    if ($n -eq 'x64' -or $n -eq 'amd64' -or $n -eq 'x86_64') { return 'amd64' }
    if ($n -eq 'arm64' -or $n -eq 'aarch64') { return 'arm64' }
    Stop-AgiInstall "unsupported architecture: $name (install.ps1 supports amd64 and arm64)"
}

# Get-AgiNativeMachine asks kernel32!IsWow64Process2 for the machine the OS
# runs on, which an emulated x64 process on ARM64 still sees as ARM64. It
# returns '' off Windows and before Windows 10 1709.
function Get-AgiNativeMachine {
    if (-not (Test-AgiWindows)) { return '' }
    try {
        if (-not ('AgiNative' -as [type])) {
            Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class AgiNative {
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool IsWow64Process2(IntPtr process, out ushort processMachine, out ushort nativeMachine);
    [DllImport("kernel32.dll")]
    private static extern IntPtr GetCurrentProcess();
    public static int NativeMachine() {
        ushort processMachine;
        ushort nativeMachine;
        if (!IsWow64Process2(GetCurrentProcess(), out processMachine, out nativeMachine)) { return 0; }
        return nativeMachine;
    }
}
'@
        }
        $code = [int][AgiNative]::NativeMachine()
        if ($code -eq 0x8664) { return 'AMD64' }
        if ($code -eq 0xAA64) { return 'ARM64' }
        if ($code -eq 0x014C) { return 'x86' }
        if ($code -eq 0x01C4) { return 'ARM' }
        if ($code -ne 0) { return ('0x{0:X4}' -f $code) }
    } catch {
        return ''
    }
    return ''
}

# Get-AgiArchName gathers the architecture names and lets Select-AgiArch pick
# the native one (install.sh does the same under Rosetta).
function Get-AgiArchName {
    $machineEnv = ''
    try {
        $key = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey('SYSTEM\CurrentControlSet\Control\Session Manager\Environment')
        if ($null -ne $key) {
            try {
                $value = $key.GetValue('PROCESSOR_ARCHITECTURE')
                if ($null -ne $value) { $machineEnv = [string]$value }
            } finally {
                $key.Dispose()
            }
        }
    } catch {
        $machineEnv = ''
    }
    $osArch = ''
    try {
        $osArch = [string][System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture
    } catch {
        $osArch = ''
    }
    return Select-AgiArch (Get-AgiNativeMachine) $machineEnv $osArch `
        ([Environment]::GetEnvironmentVariable('PROCESSOR_ARCHITEW6432')) `
        ([Environment]::GetEnvironmentVariable('PROCESSOR_ARCHITECTURE'))
}

# ---- checksums, receipt and launcher target --------------------------------

# Get-AgiChecksum returns the lowercase checksum listed for exactly $Asset in
# the text of checksums.txt (install.sh expected_sum).
function Get-AgiChecksum {
    param([string]$ChecksumsText, [string]$Asset)
    $found = @()
    foreach ($line in @($ChecksumsText -split "\r?\n")) {
        $fields = @($line.Trim() -split '\s+')
        if ($fields.Count -ne 2) { continue }
        $name = $fields[1]
        if ($name.StartsWith('*', [StringComparison]::Ordinal)) { $name = $name.Substring(1) }
        if ($name -cne $Asset) { continue }
        if (-not ($fields[0] -match '^[0-9a-fA-F]{64}\z')) { continue }
        $found += $fields[0].ToLowerInvariant()
    }
    if ($found.Count -ne 1) {
        Stop-AgiInstall "checksums.txt has no single valid entry for $Asset; nothing was installed"
    }
    return $found[0]
}

# ConvertTo-AgiJsonString prints $s as a JSON string.
function ConvertTo-AgiJsonString {
    param([string]$s)
    $e = $s.Replace('\', '\\').Replace('"', '\"')
    $e = $e.Replace("`t", '\t').Replace("`r", '\r').Replace("`n", '\n')
    return '"' + $e + '"'
}

# Format-AgiReceipt returns the install receipt in the field order and layout
# of install.sh and internal/selfupdate/receipt.go.
function Format-AgiReceipt {
    param(
        [string]$Channel, [string]$Version, [string]$Repo, [string]$Asset,
        [string]$Sha256, [string]$Signature, [datetime]$InstalledAt
    )
    $stamp = $InstalledAt.ToUniversalTime().ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", [Globalization.CultureInfo]::InvariantCulture)
    $lines = @(
        '{',
        '  "schema": 1,',
        '  "method": "install.ps1",',
        ('  "channel": ' + (ConvertTo-AgiJsonString $Channel) + ','),
        ('  "version": ' + (ConvertTo-AgiJsonString $Version) + ','),
        ('  "repo": ' + (ConvertTo-AgiJsonString $Repo) + ','),
        ('  "asset": ' + (ConvertTo-AgiJsonString $Asset) + ','),
        ('  "sha256": ' + (ConvertTo-AgiJsonString $Sha256) + ','),
        ('  "signature": ' + (ConvertTo-AgiJsonString $Signature) + ','),
        ('  "installed_at": ' + (ConvertTo-AgiJsonString $stamp)),
        '}'
    )
    return (($lines -join "`n") + "`n")
}

# Format-AgiTarget is the content of agi.target (hookcmd.ShimTargetContent).
function Format-AgiTarget {
    param([string]$AgiPath)
    return $AgiPath + "`n"
}

# Test-AgiAbsolutePath is true for a drive path (C:\ or C:/) or a UNC path.
function Test-AgiAbsolutePath {
    param([string]$p)
    if ([string]::IsNullOrEmpty($p)) { return $false }
    if ($p -cmatch '^[A-Za-z]:[\\/]') { return $true }
    return [bool]($p -cmatch '^\\\\[^\\]+\\[^\\]+')
}

# Read-AgiTarget parses agi.target like hookcmd.ParseShimTarget: it strips a
# leading BOM and one trailing line break, and returns $null for an empty
# file, more than one line or a path that is not absolute.
function Read-AgiTarget {
    param([string]$Content)
    $s = $Content
    if ($null -eq $s) { return $null }
    if ($s.Length -gt 0 -and $s[0] -eq [char]0xFEFF) { $s = $s.Substring(1) }
    if ($s.EndsWith("`r`n", [StringComparison]::Ordinal)) {
        $s = $s.Substring(0, $s.Length - 2)
    } elseif ($s.EndsWith("`n", [StringComparison]::Ordinal)) {
        $s = $s.Substring(0, $s.Length - 1)
    }
    if ($s -eq '') { return $null }
    if ($s.Contains("`r") -or $s.Contains("`n")) { return $null }
    if (-not (Test-AgiAbsolutePath $s)) { return $null }
    return $s
}

# ---- directories and PATH helpers (pure) -----------------------------------

# Get-AgiNormalPath lowercases a path, uses backslashes and drops a trailing
# one (but keeps C:\), so two spellings of a directory compare equal.
function Get-AgiNormalPath {
    param([string]$p)
    $n = $p.Replace('/', '\')
    if ($n -cmatch '^[A-Za-z]:\\+$') { return $n.Substring(0, 3).ToLowerInvariant() }
    return $n.TrimEnd('\').ToLowerInvariant()
}

# Resolve-AgiBinDir returns the validated install directory; an empty $Dir
# means %USERPROFILE%\.local\bin.
function Resolve-AgiBinDir {
    param([string]$Dir, [hashtable]$Env)
    $d = $Dir
    if ([string]::IsNullOrEmpty($d)) {
        $profileDir = $Env['USERPROFILE']
        if ([string]::IsNullOrEmpty($profileDir)) { Stop-AgiInstall 'USERPROFILE is not set; pass -BinDir' }
        $d = $profileDir + '\.local\bin'
    }
    if (-not (Test-AgiAbsolutePath $d)) {
        Stop-AgiInstall "the install directory must be an absolute path: $d"
    }
    if ($d -match '[;"*?\[\]<>|]') {
        Stop-AgiInstall "the install directory must not contain ; `" * ? [ ] < > or |: $d"
    }
    if (($d.EndsWith('\', [StringComparison]::Ordinal) -or $d.EndsWith('/', [StringComparison]::Ordinal)) -and -not ($d -cmatch '^[A-Za-z]:[\\/]\z')) {
        $d = $d.Substring(0, $d.Length - 1)
    }
    return $d
}

# Resolve-AgiDataDir returns the agent-config data directory (the launcher
# lives in its bin directory).
function Resolve-AgiDataDir {
    param([hashtable]$Env)
    $xdg = $Env['XDG_DATA_HOME']
    if (-not [string]::IsNullOrEmpty($xdg)) {
        $root = $xdg
        if ($root.EndsWith('\', [StringComparison]::Ordinal) -or $root.EndsWith('/', [StringComparison]::Ordinal)) { $root = $root.Substring(0, $root.Length - 1) }
        return $root + '\agent-config'
    }
    $profileDir = $Env['USERPROFILE']
    if ([string]::IsNullOrEmpty($profileDir)) {
        Stop-AgiInstall 'USERPROFILE is not set and XDG_DATA_HOME is empty; cannot locate the data directory'
    }
    return $profileDir + '\.local\share\agent-config'
}

# Get-AgiPathKey is the comparison form of one PATH entry.
function Get-AgiPathKey {
    param([string]$Entry)
    $e = [Environment]::ExpandEnvironmentVariables($Entry).Trim().Trim('"').Trim()
    return Get-AgiNormalPath $e
}

function Test-AgiPathEntry {
    param([string]$PathValue, [string]$Dir)
    if ([string]::IsNullOrEmpty($PathValue) -or [string]::IsNullOrEmpty($Dir)) { return $false }
    $want = Get-AgiPathKey $Dir
    foreach ($entry in $PathValue.Split(';')) {
        if ($entry.Trim() -eq '') { continue }
        if ((Get-AgiPathKey $entry) -eq $want) { return $true }
    }
    return $false
}

function Add-AgiPathEntry {
    param([string]$PathValue, [string]$Dir)
    if (Test-AgiPathEntry $PathValue $Dir) { return $PathValue }
    if ([string]::IsNullOrEmpty($PathValue)) { return $Dir }
    return $PathValue + ';' + $Dir
}

function Remove-AgiPathEntry {
    param([string]$PathValue, [string]$Dir)
    if ([string]::IsNullOrEmpty($PathValue)) { return '' }
    $want = Get-AgiPathKey $Dir
    $kept = @()
    foreach ($entry in $PathValue.Split(';')) {
        if (($entry.Trim() -ne '') -and ((Get-AgiPathKey $entry) -eq $want)) { continue }
        $kept += $entry
    }
    return ($kept -join ';')
}

# Get-AgiEnvMap reads the variables the installer uses.
function Get-AgiEnvMap {
    $map = @{}
    foreach ($name in @('GH_TOKEN', 'GITHUB_TOKEN', 'XDG_DATA_HOME', 'USERPROFILE',
            'AGENT_CONFIG_BIN_DIR', 'AGI_VERSION', 'AGI_RELEASE_BASE_URL')) {
        $map[$name] = [Environment]::GetEnvironmentVariable($name)
    }
    return $map
}

# ---- network and external tools --------------------------------------------

function Initialize-AgiNetwork {
    Add-Type -AssemblyName System.Net.Http
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
}

# Invoke-AgiHttp does one GET through HttpClient. It returns the status (0 on
# a network error or a refused URL) and the body, or saves the body to
# $OutFile. Only a 200 reads the body.
function Invoke-AgiHttp {
    param([string]$Url, [hashtable]$Headers = @{}, [bool]$Follow = $true, [string]$OutFile = '')
    $result = [pscustomobject]@{ Status = 0; Body = $null }
    if (-not (Test-AgiUrlAllowed $Url)) { return $result }
    $handler = $null
    $client = $null
    $request = $null
    $response = $null
    $stream = $null
    try {
        $handler = New-Object System.Net.Http.HttpClientHandler
        $handler.AllowAutoRedirect = $Follow
        # Authenticating corporate proxies: send the user's Windows credentials
        # to the system proxy only (not to the server). Older .NET lacks the property.
        try { $handler.DefaultProxyCredentials = [System.Net.CredentialCache]::DefaultCredentials } catch { Write-Verbose 'no DefaultProxyCredentials' }
        $handler.AutomaticDecompression = [System.Net.DecompressionMethods]'GZip, Deflate'
        $client = New-Object System.Net.Http.HttpClient($handler)
        $client.Timeout = [TimeSpan]::FromMinutes(10)
        $request = New-Object System.Net.Http.HttpRequestMessage([System.Net.Http.HttpMethod]::Get, $Url)
        foreach ($key in $Headers.Keys) {
            [void]$request.Headers.TryAddWithoutValidation([string]$key, [string]$Headers[$key])
        }
        $response = $client.SendAsync($request, [System.Net.Http.HttpCompletionOption]::ResponseHeadersRead).GetAwaiter().GetResult()
        $status = [int]$response.StatusCode
        # A redirect to a URL install.ps1 would not fetch itself is a failure.
        if (-not (Test-AgiUrlAllowed $response.RequestMessage.RequestUri.AbsoluteUri)) { $status = 0 }
        if ($status -eq 200) {
            if ($OutFile -ne '') {
                $stream = [System.IO.File]::Create($OutFile)
                $null = $response.Content.CopyToAsync($stream).GetAwaiter().GetResult()
                $stream.Dispose()
                $stream = $null
            } else {
                $result.Body = $response.Content.ReadAsStringAsync().GetAwaiter().GetResult()
            }
        }
        $result.Status = $status
    } catch {
        $result.Status = 0
        $result.Body = $null
    } finally {
        if ($null -ne $stream) { $stream.Dispose() }
        if ($null -ne $response) { $response.Dispose() }
        if ($null -ne $request) { $request.Dispose() }
        if ($null -ne $client) { $client.Dispose() }
        if ($null -ne $handler) { $handler.Dispose() }
    }
    if (($result.Status -ne 200) -and ($OutFile -ne '')) {
        Remove-Item -LiteralPath $OutFile -Force -ErrorAction SilentlyContinue
    }
    return $result
}

# Save-AgiDownload fetches $Url to $Dest (install.sh fetch: no token, up to
# two retries) and returns whether it succeeded.
function Save-AgiDownload {
    param([string]$Url, [string]$Dest)
    for ($attempt = 0; $attempt -lt 3; $attempt++) {
        $r = Invoke-AgiHttp -Url $Url -Headers @{ 'User-Agent' = 'agi-install.ps1' } -Follow $true -OutFile $Dest
        if ($r.Status -eq 200) { return $true }
        if (($r.Status -ne 0) -and ($r.Status -lt 500)) { return $false }
    }
    return $false
}

# Read-AgiReleaseTag returns the non-draft tag names of a release listing;
# it throws on JSON it cannot parse.
function Read-AgiReleaseTag {
    param([string]$Json)
    $parsed = @(ConvertFrom-Json -InputObject $Json)
    $tags = @()
    foreach ($top in $parsed) {
        # Windows PowerShell 5.1 hands a JSON array over as one object.
        foreach ($item in @($top)) {
            if ($null -eq $item) { continue }
            $props = $item.PSObject.Properties
            if ($null -eq $props['tag_name']) { continue }
            if (($null -ne $props['draft']) -and ($props['draft'].Value -eq $true)) { continue }
            $tags += [string]$props['tag_name'].Value
        }
    }
    return $tags
}

# Get-AgiReleaseTag lists the releases of $Repo (install.sh fetch_releases).
# With a token it tries an authenticated request first, following no redirect
# so the header stays on that host, and falls back to an anonymous one.
function Get-AgiReleaseTag {
    param([string]$ApiBase, [string]$Repo, [string]$Token)
    $url = "$ApiBase/repos/$Repo/releases?per_page=100"
    $headers = @{ 'User-Agent' = 'agi-install.ps1'; 'Accept' = 'application/vnd.github+json' }
    if (-not [string]::IsNullOrEmpty($Token)) {
        $authed = @{ 'User-Agent' = 'agi-install.ps1'; 'Accept' = 'application/vnd.github+json'; 'Authorization' = "Bearer $Token" }
        $r = Invoke-AgiHttp -Url $url -Headers $authed -Follow $false
        if ($r.Status -eq 200) {
            try { return (, @(Read-AgiReleaseTag $r.Body)) } catch { Write-Verbose 'unparsable authenticated listing' }
        }
        if ($r.Status -eq 401) {
            Write-AgiWarning "GitHub rejected GH_TOKEN/GITHUB_TOKEN; listing the releases of $Repo without it"
        }
    }
    for ($attempt = 0; $attempt -lt 3; $attempt++) {
        $r = Invoke-AgiHttp -Url $url -Headers $headers -Follow $true
        if ($r.Status -eq 200) {
            try { return (, @(Read-AgiReleaseTag $r.Body)) } catch { break }
        }
        if (($r.Status -ne 0) -and ($r.Status -lt 500)) { break }
    }
    Stop-AgiInstall "could not list the releases of $Repo"
}

# Resolve-AgiVersion picks the version, repo and channel (install.sh
# resolve_version).
function Resolve-AgiVersion {
    param([string]$Pin, [bool]$Pre, [string]$ApiBase, [string]$Token)
    $repo = $script:AgiRepo
    $legacyRepo = $script:AgiLegacyPreRepo
    if (-not [string]::IsNullOrEmpty($Pin)) {
        $v = $Pin
        if ($v.StartsWith('v', [StringComparison]::Ordinal)) { $v = $v.Substring(1) }
        if (-not (Test-AgiSemver $v)) { Stop-AgiInstall "invalid version: $Pin" }
        if ((Compare-AgiSemver $v $script:AgiMinVersion) -lt 0) {
            Stop-AgiInstall "version $v predates the Go agi (0.30.0); TypeScript versions are not installed by this script"
        }
        if (Test-AgiPrerelease $v) {
            # A pre-release lives on AgiRepo, or only on the archived legacy repo.
            $pickRepo = $repo
            # Get-AgiReleaseTag returns its array wrapped (, @(...)): assign the
            # result, never wrap it in @() again, or -ccontains sees a nested array.
            $mainTags = Get-AgiReleaseTag $ApiBase $repo $Token
            if (-not ($mainTags -ccontains "v$v")) {
                $legacyTags = Get-AgiReleaseTag $ApiBase $legacyRepo $Token
                if ($legacyTags -ccontains "v$v") { $pickRepo = $legacyRepo }
            }
            return [pscustomobject]@{ Version = $v; Repo = $pickRepo; Channel = 'pre' }
        }
        $channel = 'stable'
        if ($Pre) { $channel = 'pre' }
        return [pscustomobject]@{ Version = $v; Repo = $repo; Channel = $channel }
    }
    $tags = Get-AgiReleaseTag $ApiBase $repo $Token
    if (-not $Pre) {
        $stable = Select-AgiNewest $tags $false
        if ($null -eq $stable) {
            Stop-AgiInstall "no stable agi release exists yet in $repo; run with -Pre to install the newest pre-release"
        }
        return [pscustomobject]@{ Version = $stable; Repo = $repo; Channel = 'stable' }
    }
    $best = Select-AgiNewest $tags $true
    $legacy = Select-AgiNewest (Get-AgiReleaseTag $ApiBase $legacyRepo $Token) $true
    # The legacy repo wins only when strictly newer.
    if (($null -ne $legacy) -and (($null -eq $best) -or ((Compare-AgiSemver $legacy $best) -gt 0))) {
        return [pscustomobject]@{ Version = $legacy; Repo = $legacyRepo; Channel = 'pre' }
    }
    if ($null -ne $best) {
        return [pscustomobject]@{ Version = $best; Repo = $repo; Channel = 'pre' }
    }
    Stop-AgiInstall "no agi release found in $repo or $legacyRepo"
}

# Invoke-AgiNative runs an external program and returns its exit code and
# output. Stderr text is captured, never raised as an error, so it cannot
# abort the script under $ErrorActionPreference = 'Stop' in Windows
# PowerShell 5.1. With $MergeStderr false stderr is discarded.
function Invoke-AgiNative {
    param([string]$File, [string[]]$Arguments = @(), [bool]$MergeStderr = $true)
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    $code = -1
    $text = ''
    try {
        if ($MergeStderr) {
            $lines = @(& $File @Arguments 2>&1 | ForEach-Object { "$_" })
        } else {
            $lines = @(& $File @Arguments 2>$null | ForEach-Object { "$_" })
        }
        $code = $LASTEXITCODE
        $text = ($lines -join "`n")
    } catch {
        $code = -1
        $text = ''
    } finally {
        $ErrorActionPreference = $previous
    }
    return [pscustomobject]@{ ExitCode = $code; Output = $text }
}

function Test-AgiCommand {
    param([string]$Name)
    return ($null -ne (Get-Command -Name $Name -CommandType Application -ErrorAction SilentlyContinue))
}

# Test-AgiCosignUsable succeeds when cosign v3 or later is installed.
function Test-AgiCosignUsable {
    if (-not (Test-AgiCommand 'cosign')) { return $false }
    $r = Invoke-AgiNative 'cosign' @('version') $false
    $m = [regex]::Match($r.Output, '(?m)^GitVersion:\s*v?([0-9]+)\.')
    if ((-not $m.Success) -or ([int]$m.Groups[1].Value -lt 3)) {
        Write-AgiWarning 'cosign was found but is not v3 or later; not using it'
        return $false
    }
    return $true
}

# Test-AgiGhUsable succeeds when gh is installed and signed in; gh
# attestation verify needs a signed-in gh.
function Test-AgiGhUsable {
    if (-not (Test-AgiCommand 'gh')) { return $false }
    $r = Invoke-AgiNative 'gh' @('auth', 'status') $false
    if ($r.ExitCode -ne 0) {
        Write-AgiWarning 'gh was found but is not signed in (gh auth login); not using it'
        return $false
    }
    return $true
}

# Test-AgiSignature checks the signed checksums.txt (cosign) or the archive's
# attestation (gh) and returns cosign, gh or none (install.sh verify_signature).
function Test-AgiSignature {
    param(
        [string]$WebBase, [string]$Repo, [string]$Version, [string]$TmpDir,
        [string]$Asset, [bool]$RequireSignature
    )
    $identity = "https://github.com/$Repo$($script:AgiIdentitySuffix)"
    if (Test-AgiCosignUsable) {
        $bundle = Join-Path $TmpDir 'checksums.txt.sigstore.json'
        $url = Get-AgiDownloadUrl $WebBase $Repo $Version 'checksums.txt.sigstore.json'
        if (-not (Save-AgiDownload $url $bundle)) {
            Stop-AgiInstall 'could not download the signature bundle checksums.txt.sigstore.json'
        }
        Write-AgiLog 'verifying the signature of checksums.txt with cosign'
        $r = Invoke-AgiNative 'cosign' @('verify-blob', '--bundle', $bundle,
            '--certificate-identity', $identity,
            '--certificate-oidc-issuer', $script:AgiOidcIssuer,
            (Join-Path $TmpDir 'checksums.txt'))
        if ($r.Output -ne '') { [Console]::Error.WriteLine($r.Output) }
        if ($r.ExitCode -ne 0) {
            Stop-AgiInstall 'signature verification of checksums.txt failed; nothing was installed'
        }
        return 'cosign'
    }
    if (Test-AgiGhUsable) {
        $bundle = Join-Path $TmpDir 'attestation.sigstore.json'
        $url = Get-AgiDownloadUrl $WebBase $Repo $Version 'attestation.sigstore.json'
        if (-not (Save-AgiDownload $url $bundle)) {
            Stop-AgiInstall 'could not download the attestation bundle attestation.sigstore.json'
        }
        Write-AgiLog "verifying the build attestation of $Asset with gh"
        $r = Invoke-AgiNative 'gh' @('attestation', 'verify', (Join-Path $TmpDir $Asset),
            '--bundle', $bundle, '--repo', $Repo,
            '--cert-identity', $identity,
            '--cert-oidc-issuer', $script:AgiOidcIssuer)
        if ($r.Output -ne '') { [Console]::Error.WriteLine($r.Output) }
        if ($r.ExitCode -ne 0) {
            Stop-AgiInstall "attestation verification of $Asset failed; nothing was installed"
        }
        return 'gh'
    }
    if ($RequireSignature) {
        Stop-AgiInstall '-RequireSignature was given but neither cosign (v3+) nor gh is available'
    }
    Write-AgiWarning 'neither cosign (v3+) nor gh is available: only the SHA-256 checksum was verified, not the signature'
    return 'none'
}

# ---- files ------------------------------------------------------------------

function Test-AgiWindows {
    return ([Environment]::OSVersion.Platform -eq [PlatformID]::Win32NT)
}

# Expand-AgiZipEntry extracts the top-level entry $EntryName of $Zip to
# $Dest and returns whether it exists.
function Expand-AgiZipEntry {
    param([string]$Zip, [string]$EntryName, [string]$Dest)
    $archive = [System.IO.Compression.ZipFile]::OpenRead($Zip)
    try {
        foreach ($entry in $archive.Entries) {
            if ($entry.FullName -cne $EntryName) { continue }
            $in = $entry.Open()
            try {
                $out = [System.IO.File]::Create($Dest)
                try { $in.CopyTo($out) } finally { $out.Dispose() }
            } finally {
                $in.Dispose()
            }
            return $true
        }
    } finally {
        $archive.Dispose()
    }
    return $false
}

# Test-AgiTransientError is true for the errors a running or scanned file gives
# on Windows: access denied, sharing violation, lock violation (winswap.go).
function Test-AgiTransientError {
    param([System.Exception]$Exception)
    $e = $Exception
    while (($null -ne $e) -and ($null -ne $e.InnerException)) { $e = $e.InnerException }
    if ($null -eq $e) { return $false }
    if ($e -is [System.UnauthorizedAccessException]) { return $true }
    $code = $e.HResult -band 0xFFFF
    return (($code -eq 5) -or ($code -eq 32) -or ($code -eq 33))
}

# Invoke-AgiRetry runs $Operation and retries a transient error for up to 3 s
# (10 ms doubling to 50 ms, as retryTransient in winswap.go); other errors and
# the last transient one are rethrown.
function Invoke-AgiRetry {
    param([scriptblock]$Operation)
    $clock = [System.Diagnostics.Stopwatch]::StartNew()
    $delay = 10
    while ($true) {
        try {
            & $Operation
            return
        } catch {
            if (-not (Test-AgiTransientError $_.Exception)) { throw }
            if ($clock.ElapsedMilliseconds -ge 3000) { throw }
        }
        Start-Sleep -Milliseconds $delay
        $delay = [Math]::Min($delay * 2, 50)
    }
}

# Remove-AgiFileQuietly deletes a file and ignores every failure.
function Remove-AgiFileQuietly {
    param([string]$Path)
    try { [System.IO.File]::Delete($Path) } catch { $null = $_ }
}

# Install-AgiFileSet replaces each Target with its Source, all or nothing.
# $Pairs is an ordered list of @(Source, Target). A running exe can be renamed
# but not overwritten on Windows, so every target is staged as <target>.new,
# the old one moves to <target>.old and the new one takes its place. Any
# failure rolls the swapped targets back. The .old files are deleted at the
# end; a running one stays (agi removes agi.exe.old at its next start).
# $BeforeSwap runs after every target is staged and before the first swap (the
# TypeScript hand-off); if it throws, the staged files are removed.
function Install-AgiFileSet {
    param([object[]]$Pairs, [scriptblock]$BeforeSwap = $null)
    foreach ($pair in $Pairs) {
        $t = [string]$pair[1]
        if (Test-Path -LiteralPath $t -PathType Container) {
            Stop-AgiInstall "$t exists and is not a regular file; remove it or pass another -BinDir"
        }
    }
    $staged = @()
    foreach ($pair in $Pairs) {
        $src = [string]$pair[0]
        $new = [string]$pair[1] + '.new'
        try {
            Invoke-AgiRetry { [System.IO.File]::Copy($src, $new, $true) }
            $staged += $new
        } catch {
            foreach ($s in $staged) { Remove-AgiFileQuietly $s }
            Remove-AgiFileQuietly $new
            Stop-AgiInstall ('could not write to ' + (Split-Path -Parent $new))
        }
    }
    if ($null -ne $BeforeSwap) {
        try {
            $null = & $BeforeSwap
        } catch {
            foreach ($s in $staged) { Remove-AgiFileQuietly $s }
            throw
        }
    }
    $swapped = @()
    $failure = $null
    $failedTarget = ''
    foreach ($pair in $Pairs) {
        $target = [string]$pair[1]
        $new = $target + '.new'
        $old = $target + '.old'
        $failedTarget = $target
        try {
            if ([System.IO.File]::Exists($old)) {
                try {
                    Invoke-AgiRetry { [System.IO.File]::Delete($old) }
                } catch {
                    $aside = $old + '.' + [IO.Path]::GetRandomFileName()
                    Invoke-AgiRetry { [System.IO.File]::Move($old, $aside) }
                }
            }
            $hadOld = [System.IO.File]::Exists($target)
            if ($hadOld) {
                Invoke-AgiRetry { [System.IO.File]::Move($target, $old) }
            }
            $swapped += , @($target, $hadOld)
            Invoke-AgiRetry { [System.IO.File]::Move($new, $target) }
        } catch {
            $failure = $_.Exception
            break
        }
    }
    if ($null -ne $failure) {
        for ($i = @($swapped).Count - 1; $i -ge 0; $i--) {
            $target = [string]$swapped[$i][0]
            $old = $target + '.old'
            $back = $target + '.new'
            try {
                # Rename, not delete: a hook may already run the new binary, and
                # a running exe can be renamed. The .new is removed below, or by
                # agi's start-up cleanup once it is free.
                if ([System.IO.File]::Exists($target)) {
                    Remove-AgiFileQuietly $back
                    Invoke-AgiRetry { [System.IO.File]::Move($target, $back) }
                }
                if ([bool]$swapped[$i][1]) {
                    Invoke-AgiRetry { [System.IO.File]::Move($old, $target) }
                }
            } catch {
                $null = $_
            }
        }
        foreach ($pair in $Pairs) { Remove-AgiFileQuietly ([string]$pair[1] + '.new') }
        if (Test-AgiTransientError $failure) {
            Stop-AgiInstall "could not replace ${failedTarget}: it is in use; close agi and run the installer again"
        }
        Stop-AgiInstall "could not install $failedTarget"
    }
    foreach ($pair in $Pairs) {
        $target = [string]$pair[1]
        $old = $target + '.old'
        try {
            [System.IO.File]::Delete($old)
        } catch {
            if ($target -eq [string]$Pairs[0][1]) {
                Write-AgiLog "kept $old while it is in use; agi removes it at its next start"
            }
        }
    }
}

# Write-AgiTextFile writes $Text as UTF-8 without a BOM to a temporary file
# next to $Path, then replaces $Path with it.
# Enter-AgiUpdateLock creates <agi.exe>.updating like self-update's
# acquireUpdateLock (internal/selfupdate/winswap.go): while it is fresh, an agi
# that starts mid-swap skips its start-up cleanup (CleanupAfterUpdate), which
# would otherwise move agi.exe.old back over a missing agi.exe. A lock older
# than 10 minutes is left by a crash and is taken over.
function Enter-AgiUpdateLock {
    param([string]$Lock)
    for ($attempt = 0; $attempt -lt 2; $attempt++) {
        try {
            $stream = [System.IO.File]::Open($Lock, [System.IO.FileMode]::CreateNew, [System.IO.FileAccess]::Write, [System.IO.FileShare]::None)
            $stream.Dispose()
            return
        } catch {
            if (-not [System.IO.File]::Exists($Lock)) { Stop-AgiInstall "could not create $Lock" }
        }
        $age = [datetime]::UtcNow - [System.IO.File]::GetLastWriteTimeUtc($Lock)
        if ($age -lt [TimeSpan]::FromMinutes(10)) {
            Stop-AgiInstall "another agi update is running (remove $Lock if none is)"
        }
        try { [System.IO.File]::Delete($Lock) } catch { Stop-AgiInstall "could not remove the stale $Lock" }
    }
    Stop-AgiInstall "could not create $Lock"
}

function Exit-AgiUpdateLock {
    param([string]$Lock)
    try { [System.IO.File]::Delete($Lock) } catch { $null = $_ }
}

function Write-AgiTextFile {
    param([string]$Path, [string]$Text, [string]$FailureMessage)
    $tmp = $Path + '.install.' + $PID
    try {
        $bytes = (New-Object System.Text.UTF8Encoding($false)).GetBytes($Text)
        [System.IO.File]::WriteAllBytes($tmp, $bytes)
        if (Test-Path -LiteralPath $Path -PathType Leaf) {
            # File.Replace swaps the file in one step on both 5.1 and 7, so a hook
            # launcher never sees agi.target missing. It needs a real backup path:
            # PowerShell passes $null to it as "", which it rejects.
            $bak = $Path + '.install-backup.' + $PID
            [System.IO.File]::Replace($tmp, $Path, $bak)
            Remove-Item -LiteralPath $bak -Force -ErrorAction SilentlyContinue
        } else {
            Move-Item -LiteralPath $tmp -Destination $Path -Force
        }
    } catch {
        Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue
        Stop-AgiInstall $FailureMessage
    }
}

# ---- user PATH ---------------------------------------------------------------

# Send-AgiEnvironmentChange broadcasts WM_SETTINGCHANGE so new terminals see
# the PATH change; a failure is only a warning.
function Send-AgiEnvironmentChange {
    try {
        if (-not ('AgiNative.EnvBroadcast' -as [type])) {
            Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
namespace AgiNative {
    public static class EnvBroadcast {
        [DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Auto)]
        private static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);
        public static bool Send() {
            UIntPtr result;
            IntPtr rv = SendMessageTimeout(new IntPtr(0xffff), 0x1A, UIntPtr.Zero, "Environment", 2, 5000, out result);
            return rv != IntPtr.Zero;
        }
    }
}
'@
        }
        if (-not [AgiNative.EnvBroadcast]::Send()) {
            Write-AgiWarning 'could not tell running programs about the PATH change; open a new terminal'
        }
    } catch {
        Write-AgiWarning 'could not tell running programs about the PATH change; open a new terminal'
    }
}

# Update-AgiUserPath rewrites the user PATH (HKCU\Environment, value Path)
# keeping its registry kind, because [Environment]::SetEnvironmentVariable
# would flatten a REG_EXPAND_SZ value. $Add true adds $Dir, false removes it.
# It returns whether the value changed; with $DryRun it only reports that.
function Update-AgiUserPath {
    param([string]$Dir, [bool]$Add, [bool]$DryRun = $false)
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    if ($null -eq $key) { Stop-AgiInstall 'could not open the user environment in the registry' }
    try {
        $current = $key.GetValue('Path', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $kind = [Microsoft.Win32.RegistryValueKind]::String
        if ($null -ne $current) {
            $current = [string]$current
            if ($key.GetValueKind('Path') -eq [Microsoft.Win32.RegistryValueKind]::ExpandString) {
                $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
            }
        } else {
            $current = ''
        }
        if ($Add) {
            $next = Add-AgiPathEntry $current $Dir
            if (($kind -eq [Microsoft.Win32.RegistryValueKind]::String) -and ($null -eq $key.GetValue('Path', $null)) -and $next.Contains('%')) {
                $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
            }
        } else {
            $next = Remove-AgiPathEntry $current $Dir
        }
        if ($next -ceq $current) { return $false }
        if ($DryRun) { return $true }
        $key.SetValue('Path', $next, $kind)
    } finally {
        $key.Dispose()
    }
    Send-AgiEnvironmentChange
    return $true
}

# ---- TypeScript hand-off (install.sh find_ts_install, handoff) --------------

# ConvertFrom-AgiShellPath turns a path from a TypeScript wrapper written under
# Git Bash into a Windows path: /c/rest is C:\rest, a drive or UNC path keeps
# its form with backslashes, anything else (relative, /tmp) is $null.
function ConvertFrom-AgiShellPath {
    param([string]$p)
    if ([string]::IsNullOrEmpty($p)) { return $null }
    $m = [regex]::Match($p, '^/([A-Za-z])(?:/(.*))?\z')
    if ($m.Success) {
        return $m.Groups[1].Value.ToUpperInvariant() + ':\' + $m.Groups[2].Value.Replace('/', '\')
    }
    if (Test-AgiAbsolutePath $p) { return $p.Replace('/', '\') }
    return $null
}

# Read-AgiTsWrapper parses the text of a TypeScript agent-config wrapper (the
# sh script TypeScript install.sh writes) like install.sh ts_wrapper: it
# returns Home and Bin (Bin defaults to $Dir), or $null when the text is not a
# wrapper or its AGENT_CONFIG_HOME is not an absolute path. The text is only
# read, never evaluated.
function Read-AgiTsWrapper {
    param([string]$Text, [string]$Dir)
    if ([string]::IsNullOrEmpty($Text)) { return $null }
    $t = $Text.Replace("`r`n", "`n")
    $first = $t.Split("`n")[0]
    if ($first -cne '#!/bin/sh') { return $null }
    if (-not ($t -cmatch '(?m)^export AGENT_CONFIG_HOME=')) { return $null }
    if (-not $t.Contains('dist/cli.mjs')) { return $null }
    $values = @{}
    foreach ($name in @('AGENT_CONFIG_HOME', 'AGENT_CONFIG_BIN_DIR')) {
        $m = [regex]::Match($t, '(?m)^export ' + $name + "='([^'`n]*)'$")
        $values[$name] = $null
        if ($m.Success) { $values[$name] = ConvertFrom-AgiShellPath $m.Groups[1].Value }
    }
    if ($null -eq $values['AGENT_CONFIG_HOME']) { return $null }
    $bin = $values['AGENT_CONFIG_BIN_DIR']
    if ($null -eq $bin) { $bin = $Dir }
    return [pscustomobject]@{ Home = $values['AGENT_CONFIG_HOME']; Bin = $bin }
}

# Read-AgiTsWrapperFile reads $Dir\$Name as a wrapper whose checkout has
# dist\cli.mjs; a link, a directory or a file over 64 KiB is not one.
function Read-AgiTsWrapperFile {
    param([string]$Dir, [string]$Name)
    $path = $Dir.TrimEnd('\', '/') + '\' + $Name
    try {
        $info = New-Object System.IO.FileInfo($path)
        if ((-not $info.Exists) -or ($info.Length -gt 65536)) { return $null }
        if (($info.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) { return $null }
        $w = Read-AgiTsWrapper ([System.IO.File]::ReadAllText($path)) $Dir
    } catch {
        return $null
    }
    if ($null -eq $w) { return $null }
    if (-not (Test-Path -LiteralPath ($w.Home + '\dist\cli.mjs') -PathType Leaf)) { return $null }
    return $w
}

# Find-AgiTsInstall looks for a TypeScript agent-config install like install.sh
# find_ts_install and agi's detect.FindTSInstall: an agent-config or
# model-ladder wrapper in a PATH directory or in %USERPROFILE%\.local\bin,
# else the default checkout %USERPROFILE%\.local\share\agent-config. Found is
# true when the checkout has dist\cli.mjs.
function Find-AgiTsInstall {
    param([string]$PathValue, [hashtable]$Env)
    $dirs = @()
    if (-not [string]::IsNullOrEmpty($PathValue)) {
        foreach ($entry in $PathValue.Split(';')) {
            $d = [Environment]::ExpandEnvironmentVariables($entry).Trim().Trim('"').Trim()
            if (Test-AgiAbsolutePath $d) { $dirs += $d }
        }
    }
    $profileDir = $Env['USERPROFILE']
    if (-not [string]::IsNullOrEmpty($profileDir)) { $dirs += ($profileDir + '\.local\bin') }
    foreach ($d in $dirs) {
        foreach ($name in @('agent-config', 'model-ladder')) {
            $w = Read-AgiTsWrapperFile $d $name
            if ($null -ne $w) { return [pscustomobject]@{ Found = $true; Home = $w.Home; Bin = $w.Bin } }
        }
    }
    if ([string]::IsNullOrEmpty($profileDir)) { return [pscustomobject]@{ Found = $false; Home = ''; Bin = '' } }
    $tsHome = $profileDir + '\.local\share\agent-config'
    $found = Test-Path -LiteralPath ($tsHome + '\dist\cli.mjs') -PathType Leaf
    return [pscustomobject]@{ Found = [bool]$found; Home = $tsHome; Bin = ($profileDir + '\.local\bin') }
}

# Backup-AgiWrapperSet saves the agi, agent-config and model-ladder entries of
# each of $Dirs (files and links) under $Tmp\wrappers, so a failed hand-off can
# put back what finish-upgrade removed.
function Backup-AgiWrapperSet {
    param([string[]]$Dirs, [string]$Tmp)
    $store = Join-Path $Tmp 'wrappers'
    try {
        [void](New-Item -ItemType Directory -Path $store -Force)
    } catch {
        Stop-AgiInstall 'could not back up the wrappers; nothing was changed'
    }
    $saved = @()
    $seen = @{}
    foreach ($d in $Dirs) {
        if ([string]::IsNullOrEmpty($d)) { continue }
        $key = Get-AgiNormalPath $d
        if ($seen.ContainsKey($key)) { continue }
        $seen[$key] = $true
        foreach ($name in @('agi', 'agent-config', 'model-ladder')) {
            $p = Join-Path $d $name
            $item = Get-Item -LiteralPath $p -Force -ErrorAction SilentlyContinue
            if (($null -eq $item) -or $item.PSIsContainer) { continue }
            $copy = Join-Path $store ([string]$saved.Count)
            try {
                if (($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) -ne 0) {
                    $saved += , [pscustomobject]@{ Path = $p; Link = [string](@($item.Target)[0]); Data = '' }
                } else {
                    [System.IO.File]::Copy($p, $copy, $true)
                    $saved += , [pscustomobject]@{ Path = $p; Link = ''; Data = $copy }
                }
            } catch {
                Stop-AgiInstall "could not back up $p; nothing was changed"
            }
        }
    }
    return , $saved
}

# Restore-AgiWrapperSet recreates each saved entry that is now missing; it never
# overwrites a path that exists. Files come back before links, and a link is
# made from its own directory, so a relative target (agi -> agent-config)
# resolves as it did.
function Restore-AgiWrapperSet {
    param([object[]]$Saved)
    $entries = @(@($Saved) | Where-Object { ($null -ne $_) -and ($_.Link -eq '') }) +
        @(@($Saved) | Where-Object { ($null -ne $_) -and ($_.Link -ne '') })
    foreach ($s in $entries) {
        if (Test-Path -LiteralPath $s.Path) { continue }
        try {
            if ($s.Link -ne '') {
                Push-Location -LiteralPath (Split-Path -Parent $s.Path)
                try {
                    [void](New-Item -ItemType SymbolicLink -Path $s.Path -Target $s.Link)
                } finally {
                    Pop-Location
                }
            } else {
                [System.IO.File]::Copy($s.Data, $s.Path, $false)
            }
        } catch {
            Write-AgiWarning "could not restore $($s.Path)"
        }
    }
}

# Test-AgiHandoffPartial is true when finish-upgrade output shows the take-over
# finished and only removing the TypeScript checkout or wrappers failed.
function Test-AgiHandoffPartial {
    param([string]$Output)
    if ($Output -cmatch '(?m)^error: finish-upgrade failed:') { return $false }
    return [bool]($Output -cmatch '(?m)^error: (the TypeScript checkout and wrappers were left:|could not remove )')
}

# Invoke-AgiHandoff runs the downloaded agi's finish-upgrade --yes to take over
# the TypeScript install (install.sh handoff), with the wrapper directory first
# on PATH. It returns $true when only removing the checkout or wrappers failed;
# on any other failure it puts the wrappers back and stops.
function Invoke-AgiHandoff {
    param([string]$Agi, $Ts, [string]$BinPath, [string]$Tmp)
    $saved = Backup-AgiWrapperSet @($Ts.Bin, $BinPath) $Tmp
    $oldPath = $env:Path
    $env:Path = $Ts.Bin + ';' + (Remove-AgiPathEntry $env:Path $Ts.Bin)
    Write-AgiLog "taking over the TypeScript install at $($Ts.Home) with agi finish-upgrade"
    $r = $null
    try {
        $r = Invoke-AgiNative $Agi @('finish-upgrade', '--yes')
    } finally {
        $env:Path = $oldPath
        # Interrupted (Ctrl+C): put the wrappers back. finish-upgrade may have
        # been stopped part way; running install.ps1 again finishes the job.
        if ($null -eq $r) { Restore-AgiWrapperSet $saved }
    }
    if ($r.Output -ne '') { [Console]::Error.WriteLine($r.Output) }
    if ($r.ExitCode -eq 0) {
        Write-AgiLog 'finish-upgrade took over the TypeScript install'
        return $false
    }
    if (Test-AgiHandoffPartial $r.Output) {
        Write-AgiWarning 'agi finish-upgrade took over the hooks but left part of the TypeScript checkout or wrappers; installing agi so the hooks keep working'
        return $true
    }
    Restore-AgiWrapperSet $saved
    Stop-AgiInstall "agi finish-upgrade failed (exit $($r.ExitCode)); agi was not installed and the TypeScript install at $($Ts.Home) was left in place"
}

# ---- main --------------------------------------------------------------------

# Invoke-AgiUninstall removes what install.ps1 installed (install.sh uninstall).
function Invoke-AgiUninstall {
    param([string]$BinPath, [string]$DataDir, [bool]$DryRun)
    $receipt = $BinPath + '\' + $script:AgiReceiptName
    $notOurs = "no install.ps1 receipt at $receipt; refusing to remove files install.ps1 did not install"
    if (-not (Test-Path -LiteralPath $receipt -PathType Leaf)) { Stop-AgiInstall $notOurs }
    $method = $null
    try {
        $doc = ConvertFrom-Json -InputObject ([System.IO.File]::ReadAllText($receipt))
        $prop = $doc.PSObject.Properties['method']
        if ($null -ne $prop) { $method = [string]$prop.Value }
    } catch {
        $method = $null
    }
    if ($method -cne 'install.ps1') { Stop-AgiInstall $notOurs }

    $agi = $BinPath + '\agi.exe'
    $launcherDir = $DataDir + '\bin'
    $targetFile = $launcherDir + '\agi.target'
    $paths = @($agi, ($agi + '.old'), ($agi + '.new'))
    # Old binaries Install-AgiFileSet moved aside because they were running.
    $paths += @(Get-ChildItem -LiteralPath $BinPath -Filter 'agi.exe.old.*' -File -Force -ErrorAction SilentlyContinue | ForEach-Object { $_.FullName })
    # The launcher may belong to another channel (for example Scoop): it is
    # removed only when agi.target names this install.
    if (Test-Path -LiteralPath $targetFile -PathType Leaf) {
        $named = $null
        try {
            $named = Read-AgiTarget ((New-Object System.Text.UTF8Encoding($false)).GetString([System.IO.File]::ReadAllBytes($targetFile)))
        } catch {
            $named = $null
        }
        if (($null -ne $named) -and ((Get-AgiNormalPath $named) -eq (Get-AgiNormalPath $agi))) {
            $paths += @(($launcherDir + '\agi.exe'), ($launcherDir + '\agi.exe.old'), ($launcherDir + '\agi.exe.new'))
            $paths += @(Get-ChildItem -LiteralPath $launcherDir -Filter 'agi.exe.old.*' -File -Force -ErrorAction SilentlyContinue | ForEach-Object { $_.FullName })
            $paths += $targetFile
        } else {
            Write-AgiLog "left the hook launcher $launcherDir in place: agi.target does not name $agi"
        }
    }
    # The receipt goes last so a failed run can be repeated.
    $paths += $receipt
    foreach ($p in $paths) {
        if (-not (Test-Path -LiteralPath $p -PathType Leaf)) { continue }
        if ($DryRun) {
            Write-AgiLog "would remove $p"
            continue
        }
        try {
            Remove-Item -LiteralPath $p -Force
        } catch {
            Stop-AgiInstall "could not remove $p; close running agi processes and run -Uninstall again"
        }
        Write-AgiLog "removed $p"
    }
    if (Test-AgiWindows) {
        if (Update-AgiUserPath -Dir $BinPath -Add $false -DryRun $DryRun) {
            if ($DryRun) {
                Write-AgiLog "would remove $BinPath from your user PATH"
            } else {
                Write-AgiLog "removed $BinPath from your user PATH"
            }
        }
        if (-not $DryRun) { $env:Path = Remove-AgiPathEntry $env:Path $BinPath }
    }
}

# Invoke-AgiRun is the install flow; Invoke-AgiInstall wraps it with error
# handling. Its output is discarded, so it only writes to stderr.
function Invoke-AgiRun {
    param(
        [bool]$Pre, [string]$VersionPin, [string]$BinDirArg, [bool]$RequireSignature,
        [bool]$DryRun, [bool]$Uninstall
    )
    $envMap = Get-AgiEnvMap
    if ([string]::IsNullOrEmpty($VersionPin)) { $VersionPin = $envMap['AGI_VERSION'] }
    if ([string]::IsNullOrEmpty($BinDirArg)) { $BinDirArg = $envMap['AGENT_CONFIG_BIN_DIR'] }
    $ts = [pscustomobject]@{ Found = $false; Home = ''; Bin = '' }
    if ((-not $Uninstall) -and (Test-AgiWindows)) {
        $ts = Find-AgiTsInstall $env:Path $envMap
        if ($ts.Found) {
            Write-AgiLog "found a TypeScript agent-config install at $($ts.Home) (wrappers in $($ts.Bin))"
            # Its wrapper directory is the default install directory, as in install.sh.
            if ([string]::IsNullOrEmpty($BinDirArg)) { $BinDirArg = $ts.Bin }
        }
    }
    $binPath = Resolve-AgiBinDir $BinDirArg $envMap
    $dataDir = Resolve-AgiDataDir $envMap
    $launcherDir = $dataDir + '\bin'
    if ((Get-AgiNormalPath $binPath) -eq (Get-AgiNormalPath $launcherDir)) {
        Stop-AgiInstall "the install directory must not be the hook launcher directory $launcherDir"
    }
    $windowsOnly = 'install.ps1 supports Windows only; on Linux and macOS use install.sh'

    if ($Uninstall) {
        if ((-not $DryRun) -and (-not (Test-AgiWindows))) { Stop-AgiInstall $windowsOnly }
        Invoke-AgiUninstall $binPath $dataDir $DryRun
        return
    }

    $arch = Get-AgiArchName
    $webBase = 'https://github.com'
    $apiBase = 'https://api.github.com'
    $override = $envMap['AGI_RELEASE_BASE_URL']
    if (-not [string]::IsNullOrEmpty($override)) {
        $base = Resolve-AgiReleaseBase $override
        $webBase = $base
        $apiBase = $base
        $script:AgiAllowHttp = $true
        Write-AgiWarning "AGI_RELEASE_BASE_URL is set; downloading from $base (test only)"
    }
    Initialize-AgiNetwork

    $token = Get-AgiListingToken $apiBase $envMap
    $pick = Resolve-AgiVersion $VersionPin $Pre $apiBase $token
    $ver = $pick.Version
    $repo = $pick.Repo
    $channel = $pick.Channel
    $asset = Get-AgiAssetName $ver $arch
    $dirUrl = Get-AgiDownloadUrl $webBase $repo $ver ''
    Write-AgiLog "selected agi $ver ($channel) from $repo for windows/$arch"

    $agiPath = $binPath + '\agi.exe'
    if ($DryRun) {
        Write-AgiLog "dry run: would download $dirUrl$asset, verify it and install $agiPath"
        if ($ts.Found) {
            Write-AgiLog "dry run: would run agi finish-upgrade to take over the TypeScript install at $($ts.Home) before installing agi"
        }
        return
    }
    if (-not (Test-AgiWindows)) { Stop-AgiInstall $windowsOnly }

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('agi-install.' + [IO.Path]::GetRandomFileName().Replace('.', ''))
    try {
        try {
            [void](New-Item -ItemType Directory -Path $tmp -Force)
        } catch {
            Stop-AgiInstall 'could not create a temporary directory'
        }
        $sumsFile = Join-Path $tmp 'checksums.txt'
        $zipFile = Join-Path $tmp $asset
        if (-not (Save-AgiDownload ($dirUrl + 'checksums.txt') $sumsFile)) {
            Stop-AgiInstall "could not download checksums.txt for v$ver from $repo"
        }
        if (-not (Save-AgiDownload ($dirUrl + $asset) $zipFile)) {
            Stop-AgiInstall "could not download $asset (v$ver from $repo)"
        }

        # The signature check comes before the checksum compare, as in install.sh.
        $signature = Test-AgiSignature $webBase $repo $ver $tmp $asset $RequireSignature

        $want = Get-AgiChecksum ([System.IO.File]::ReadAllText($sumsFile)) $asset
        $got = (Get-FileHash -LiteralPath $zipFile -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($got -ne $want) {
            Stop-AgiInstall "checksum mismatch for $asset (want $want, got $got); nothing was installed"
        }
        Write-AgiLog "checksum of $asset verified"

        # Only now is anything from the archive written out or run.
        $xdir = Join-Path $tmp 'x'
        [void](New-Item -ItemType Directory -Path $xdir -Force)
        $newAgi = Join-Path $xdir 'agi.exe'
        $newShim = Join-Path $xdir 'agi-hook-shim.exe'
        if (-not (Expand-AgiZipEntry $zipFile 'agi.exe' $newAgi)) {
            Stop-AgiInstall "$asset does not contain agi.exe"
        }
        if (-not (Expand-AgiZipEntry $zipFile 'agi-hook-shim.exe' $newShim)) {
            Stop-AgiInstall "$asset does not contain agi-hook-shim.exe"
        }
        $run = Invoke-AgiNative $newAgi @('--version') $false
        if ($run.ExitCode -ne 0) { Stop-AgiInstall 'the downloaded agi does not run on this system' }
        $ran = $run.Output.Trim()
        if ($ran -ne $ver) { Stop-AgiInstall "the downloaded agi reports version $ran, expected $ver" }

        try {
            [void](New-Item -ItemType Directory -Path $binPath -Force)
        } catch {
            Stop-AgiInstall "could not create $binPath"
        }
        try {
            [void](New-Item -ItemType Directory -Path $launcherDir -Force)
        } catch {
            Stop-AgiInstall "could not create $launcherDir"
        }
        $receiptPath = $binPath + '\' + $script:AgiReceiptName
        if (Test-Path -LiteralPath $receiptPath -PathType Container) {
            Stop-AgiInstall "$receiptPath exists and is not a regular file; remove it or pass another -BinDir"
        }

        # Both binaries are swapped together; the receipt, agi.target and PATH
        # are written only after that succeeded, so a failure keeps the old install.
        $launcherPath = $launcherDir + '\agi.exe'
        $targetPath = $launcherDir + '\agi.target'
        $updateLock = $agiPath + '.updating'
        # The hand-off runs once both binaries are staged, so after it only the
        # renames and the two small files can fail.
        $handoff = $null
        if ($ts.Found) {
            $handoff = {
                $script:AgiHandoffPartial = Invoke-AgiHandoff $newAgi $ts $binPath $tmp
                $script:AgiHandedOff = $true
            }
        }
        Enter-AgiUpdateLock $updateLock
        try {
            try {
                Install-AgiFileSet @(@($newAgi, $agiPath), @($newShim, $launcherPath)) $handoff
                Write-AgiLog "installed $agiPath ($ver)"

                $receiptText = Format-AgiReceipt $channel $ver $repo $asset $got $signature ([datetime]::UtcNow)
                Write-AgiTextFile $receiptPath $receiptText "could not write the install receipt $receiptPath"

                Write-AgiTextFile $targetPath (Format-AgiTarget $agiPath) "could not write the hook launcher target $targetPath"
                Write-AgiLog "installed the hook launcher $launcherPath"
            } catch {
                # After the take-over the hooks run the launcher, so say how to finish.
                if ($script:AgiHandedOff) {
                    Stop-AgiInstall ($_.Exception.Message + '; the TypeScript install was already taken over and the agi hooks need agi: run install.ps1 again')
                }
                throw
            }
        } finally {
            Exit-AgiUpdateLock $updateLock
        }

        if (Update-AgiUserPath -Dir $binPath -Add $true) {
            Write-AgiLog "added $binPath to your user PATH; open a new terminal to use agi"
        } else {
            Write-AgiLog "$binPath is already on your user PATH"
        }
        if (-not (Test-AgiPathEntry $env:Path $binPath)) { $env:Path = Add-AgiPathEntry $env:Path $binPath }
        if ($script:AgiHandoffPartial) {
            Stop-AgiInstall "the TypeScript checkout or wrappers at $($ts.Home) / $($ts.Bin) were not fully removed; run the commands printed above, then run install.ps1 again"
        }
        Write-AgiLog "done: run 'agi --version' to check"
    } finally {
        if (Test-Path -LiteralPath $tmp) {
            Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
        }
    }
}

# Invoke-AgiInstall is the entry point: it returns the exit code (0 or 1).
function Invoke-AgiInstall {
    param(
        [bool]$Pre, [string]$VersionPin, [string]$BinDirArg, [bool]$RequireSignature,
        [bool]$DryRun, [bool]$Uninstall, [bool]$Help
    )
    if ($Help) {
        Write-AgiUsage
        return 0
    }
    try {
        $null = Invoke-AgiRun -Pre $Pre -VersionPin $VersionPin -BinDirArg $BinDirArg `
            -RequireSignature $RequireSignature -DryRun $DryRun -Uninstall $Uninstall
        return 0
    } catch {
        $message = $_.Exception.Message
        [Console]::Error.WriteLine("install.ps1: error: $message")
        return 1
    }
}

if ($MyInvocation.InvocationName -eq '.') { return }   # dot-sourced by tests: define functions only
$agiCode = Invoke-AgiInstall -Pre $Pre.IsPresent -VersionPin $Version -BinDirArg $BinDir `
    -RequireSignature $RequireSignature.IsPresent -DryRun $DryRun.IsPresent `
    -Uninstall $Uninstall.IsPresent -Help $Help.IsPresent
if ($PSCommandPath) { exit $agiCode }                   # run with -File
if ($agiCode -ne 0) { throw "install.ps1 failed (exit $agiCode)" }  # run as & ([scriptblock]::Create(...)): never `exit` the user's shell
