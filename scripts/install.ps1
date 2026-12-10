# EGA Forge Studio Windows installer (PowerShell 5.1 and PowerShell 7+)
#
# One-line install:
#   irm https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.ps1 | iex
#
# Environment variables (for irm | iex):
#   $env:EGA_VERSION = "v0.5.0"      Install a specific version (default: latest release)
#   $env:EGA_CLI_ONLY = "1"          Install CLI only, skip EGA Studio desktop app
#   $env:EGA_HOME = "C:\path\.ega"   Custom install root (default: $HOME\.ega)
#   $env:EGA_NO_MODIFY_PATH = "1"    Do not modify User Path
param(
    [string]$Version = "",
    [switch]$CliOnly,
    [switch]$NoModifyPath,
    [switch]$Help
)

$ErrorActionPreference = "Stop"
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch {
    # PowerShell 7+ uses modern TLS by default.
}

$Repo = "Fudan-RobotEGA/ega-forge-studio"
$ApiBase = if ($env:EGA_API_BASE) { $env:EGA_API_BASE.TrimEnd("/") } else { "https://api.github.com/repos/$Repo" }
$ReleaseBase = if ($env:EGA_RELEASE_BASE) { $env:EGA_RELEASE_BASE.TrimEnd("/") } else { "https://github.com/$Repo/releases/download" }

if (-not $Version -and $env:EGA_VERSION) { $Version = $env:EGA_VERSION }
if (-not $CliOnly -and $env:EGA_CLI_ONLY -eq "1") { $CliOnly = $true }
if (-not $NoModifyPath -and $env:EGA_NO_MODIFY_PATH -eq "1") { $NoModifyPath = $true }

function Show-Usage {
    Write-Host @'
EGA Forge Studio Windows Installer

Usage:
  irm https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.ps1 | iex
  pwsh -NoProfile -File scripts/install.ps1 [-Version v0.5.0] [-CliOnly] [-NoModifyPath]

Default install paths:
  CLI    : %USERPROFILE%\.ega\cli\ega.exe (added to User Path)
  Studio : %USERPROFILE%\.ega\studio\ega-studio.exe
'@
}

if ($Help) {
    Show-Usage
    if ($PSCommandPath) { exit 0 } else { return }
}

function Fail([string]$Message) {
    throw [System.Exception]::new($Message)
}

function Step([string]$Text) {
    Write-Host ""
    Write-Host "== $Text" -ForegroundColor Cyan
}

function Ok([string]$Text) {
    Write-Host "   ok    $Text" -ForegroundColor Green
}

function Info([string]$Text) {
    Write-Host "   ..    $Text"
}

function Get-RequestHeaders {
    $headers = @{ "User-Agent" = "ega-installer" }
    $token = if ($env:GH_TOKEN) { $env:GH_TOKEN } elseif ($env:GITHUB_TOKEN) { $env:GITHUB_TOKEN } else { "" }
    if ($token) { $headers["Authorization"] = "Bearer $($token.Trim())" }
    return $headers
}

function Get-LatestTag {
    if (-not $env:EGA_API_BASE) {
        try {
            $req = [System.Net.HttpWebRequest]::Create("https://github.com/$Repo/releases/latest")
            $req.Method = "HEAD"
            $req.AllowAutoRedirect = $false
            $req.UserAgent = "ega-installer"
            $resp = $req.GetResponse()
            try {
                $loc = $resp.Headers["Location"]
                if ($loc -and $loc -match '/releases/tag/([^/?#]+)$') {
                    return $Matches[1].Trim()
                }
            } finally {
                $resp.Close()
            }
        } catch {
            # Fallback to GitHub API below.
        }
    }
    $url = "$ApiBase/releases/latest"
    try {
        $resp = Invoke-RestMethod -Uri $url -Headers (Get-RequestHeaders) -UseBasicParsing
    } catch {
        Fail "Failed to fetch latest release ($url): $($_.Exception.Message)"
    }
    if (-not $resp -or -not $resp.tag_name) {
        Fail "GitHub API response missing tag_name ($url)"
    }
    return "$($resp.tag_name)".Trim()
}

function Invoke-Download([string]$Url, [string]$Destination) {
    $parent = Split-Path -Parent $Destination
    if ($parent) { New-Item -ItemType Directory -Force -Path $parent | Out-Null }
    $progressPref = $ProgressPreference
    $ProgressPreference = "SilentlyContinue"
    try {
        Invoke-WebRequest -Uri $Url -OutFile $Destination -Headers (Get-RequestHeaders) -UseBasicParsing
    } catch {
        Remove-Item -LiteralPath $Destination -Force -ErrorAction SilentlyContinue
        Fail "Download failed ($Url): $($_.Exception.Message)"
    } finally {
        $ProgressPreference = $progressPref
    }
}

function Get-Sha256Hex([string]$FilePath) {
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $stream = [System.IO.File]::OpenRead($FilePath)
        try {
            $bytes = $sha.ComputeHash($stream)
            return ([System.BitConverter]::ToString($bytes) -replace "-", "").ToLowerInvariant()
        } finally {
            $stream.Dispose()
        }
    } finally {
        $sha.Dispose()
    }
}

function Assert-Checksum([string]$FilePath, [string]$AssetName, [string]$ChecksumText) {
    $pattern = "(?m)^([0-9a-f]{64})  " + [regex]::Escape($AssetName) + "\r?$"
    if ($ChecksumText -notmatch $pattern) {
        Fail "checksums.txt is missing SHA-256 entry for $AssetName"
    }
    $expected = $Matches[1].ToLowerInvariant()
    $actual = Get-Sha256Hex $FilePath
    if ($actual -ne $expected) {
        Fail "SHA-256 mismatch for $AssetName (expected $expected, got $actual)"
    }
}

function Assert-WindowsExecutable([string]$FilePath, [string]$AssetName) {
    $info = Get-Item -LiteralPath $FilePath
    if ($info.Length -lt 1048576) {
        Fail "$AssetName is too small ($($info.Length) B); not a valid release binary"
    }
    $stream = [System.IO.File]::OpenRead($FilePath)
    try {
        $buf = New-Object byte[] 2
        $read = $stream.Read($buf, 0, 2)
        if ($read -ne 2 -or $buf[0] -ne 0x4D -or $buf[1] -ne 0x5A) {
            Fail "$AssetName is not a valid Windows executable (missing MZ header)"
        }
    } finally {
        $stream.Dispose()
    }
}

function Assert-CLIVersion([string]$FilePath, [string]$ExpectedVersion) {
    try {
        $versionOutput = (& $FilePath version 2>&1 | Out-String).Trim()
        $versionExitCode = $LASTEXITCODE
    } catch {
        Fail "Failed to run staged CLI version check: $($_.Exception.Message)"
    }
    if ($versionExitCode -ne 0) {
        Fail "Staged CLI version check failed: $versionOutput"
    }
    $firstLine = (($versionOutput -split "`n")[0]).Trim()
    $pattern = "^EGA\s+.*(?:\s)v?" + [regex]::Escape($ExpectedVersion) + "(?:\s|$)"
    if ($firstLine -notmatch $pattern) {
        Fail "Staged CLI version does not match $ExpectedVersion : $versionOutput"
    }
    Ok $firstLine
}

function Install-Binary([string]$StagedPath, [string]$TargetPath, [string]$Label) {
    $backup = "$TargetPath.old"
    Remove-Item -LiteralPath $backup -Force -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath $TargetPath) {
        try {
            Move-Item -LiteralPath $TargetPath -Destination $backup -Force
        } catch {
            Fail "Cannot replace $TargetPath (close running $Label first): $($_.Exception.Message)"
        }
    }
    try {
        Move-Item -LiteralPath $StagedPath -Destination $TargetPath -Force
    } catch {
        if (Test-Path -LiteralPath $backup) {
            Move-Item -LiteralPath $backup -Destination $TargetPath -Force -ErrorAction SilentlyContinue
        }
        Fail "Failed to install $TargetPath : $($_.Exception.Message)"
    }
    Remove-Item -LiteralPath $backup -Force -ErrorAction SilentlyContinue
}

function Add-UserPath([string]$Directory) {
    $normalizedTarget = $Directory.TrimEnd("\", "/")
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    $entries = @()
    if ($userPath) {
        $entries = $userPath -split ";" | Where-Object { $_ -and $_.Trim() }
    }
    $exists = $false
    foreach ($entry in $entries) {
        if ($entry.Trim().TrimEnd("\", "/").Equals($normalizedTarget, [System.StringComparison]::OrdinalIgnoreCase)) {
            $exists = $true
            break
        }
    }
    if ($exists) {
        Ok "User Path already contains $Directory"
    } else {
        $updated = if ($userPath) { "$userPath;$Directory" } else { $Directory }
        [Environment]::SetEnvironmentVariable("Path", $updated, "User")
        Ok "Added $Directory to User Path"
    }

    $sessionEntries = ($env:Path -split ";") | Where-Object { $_ -and $_.Trim() }
    $inSession = $false
    foreach ($entry in $sessionEntries) {
        if ($entry.Trim().TrimEnd("\", "/").Equals($normalizedTarget, [System.StringComparison]::OrdinalIgnoreCase)) {
            $inSession = $true
            break
        }
    }
    if (-not $inSession) {
        $env:Path = "$Directory;$env:Path"
    }
}

try {
    $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    if (-not [Environment]::Is64BitOperatingSystem -or $arch -ne "AMD64") {
        Fail "Only Windows amd64 assets are published; detected architecture: $arch"
    }

    $egaHome = if ($env:EGA_HOME) { $env:EGA_HOME } else { Join-Path $HOME ".ega" }
    $cliDir = Join-Path $egaHome "cli"
    $cliCache = Join-Path $cliDir "cache"
    $studioDir = Join-Path $egaHome "studio"
    $studioCache = Join-Path $studioDir "cache"
    New-Item -ItemType Directory -Force -Path $cliCache | Out-Null
    if (-not $CliOnly) {
        New-Item -ItemType Directory -Force -Path $studioCache | Out-Null
    }

    Step "Resolve version"
    if ($Version) {
        $Tag = if ($Version.StartsWith("v")) { $Version.Trim() } else { "v$($Version.Trim())" }
    } else {
        $Tag = Get-LatestTag
    }
    Ok "Target version: $Tag"

    $checksumFile = Join-Path $cliCache "checksums.txt"
    $cliStaged = Join-Path $cliCache "ega-windows-amd64.tmp.exe"
    $studioStaged = Join-Path $studioCache "ega-studio-windows-amd64.exe.tmp"

    try {
        Step "Download checksums"
        $checksumUrl = "$ReleaseBase/$Tag/checksums.txt"
        Info $checksumUrl
        Invoke-Download $checksumUrl $checksumFile
        $checksumText = [System.IO.File]::ReadAllText($checksumFile, [System.Text.UTF8Encoding]::new($false))
        Ok "checksums.txt ready"

        Step "Install ega CLI"
        $cliAsset = "ega-windows-amd64.exe"
        $cliUrl = "$ReleaseBase/$Tag/$cliAsset"
        Info $cliUrl
        Invoke-Download $cliUrl $cliStaged
        Assert-Checksum $cliStaged $cliAsset $checksumText
        Assert-WindowsExecutable $cliStaged $cliAsset
        Assert-CLIVersion $cliStaged ($Tag -replace '^v', '')
        $cliTarget = Join-Path $cliDir "ega.exe"
        Install-Binary $cliStaged $cliTarget "ega.exe"
        Ok "Installed $cliTarget"

        if (-not $CliOnly) {
            Step "Install EGA Studio"
            $studioAsset = "ega-studio-windows-amd64.exe"
            $studioUrl = "$ReleaseBase/$Tag/$studioAsset"
            Info $studioUrl
            Invoke-Download $studioUrl $studioStaged
            Assert-Checksum $studioStaged $studioAsset $checksumText
            Assert-WindowsExecutable $studioStaged $studioAsset
            $studioTarget = Join-Path $studioDir "ega-studio.exe"
            Install-Binary $studioStaged $studioTarget "ega-studio.exe"
            [System.IO.File]::WriteAllText((Join-Path $studioDir "VERSION"), "$Tag`n", [System.Text.UTF8Encoding]::new($false))
            Ok "Installed $studioTarget"
        }
    } finally {
        Remove-Item -LiteralPath $checksumFile, $cliStaged, $studioStaged -Force -ErrorAction SilentlyContinue
    }

    Step "Configure PATH"
    if ($NoModifyPath) {
        Info "Skipped Path update (-NoModifyPath / EGA_NO_MODIFY_PATH=1)"
    } else {
        Add-UserPath $cliDir
    }

    Step "Check toolchain"
    $prevErrorPref = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        & $cliTarget --no-update-check doctor --strict *> $null
        if ($LASTEXITCODE -eq 0) {
            Ok "Firmware build toolchain is ready (run 'ega doctor' for details)"
        } else {
            Info "Firmware build toolchain is incomplete (does not affect 'ega' installation):"
            & $cliTarget --no-update-check doctor
            if ($LASTEXITCODE -ne 0) {
                Info "Run 'ega doctor' anytime to check your firmware build and flash toolchain."
            }
        }
    } catch {
        Info "Run 'ega doctor' anytime to check your firmware build and flash toolchain."
    } finally {
        $ErrorActionPreference = $prevErrorPref
    }

    Write-Host ""
    Write-Host "Installation complete!" -ForegroundColor Green
    Write-Host "  CLI    : $(Join-Path $cliDir 'ega.exe')"
    if (-not $CliOnly) {
        Write-Host "  Studio : $(Join-Path $studioDir 'ega-studio.exe')"
    }
    Write-Host ""
    Write-Host "You can run 'ega' in this terminal now; restart other open terminals to pick up PATH."
} catch {
    Write-Host "Error: $($_.Exception.Message)" -ForegroundColor Red
    if ($PSCommandPath) { exit 1 }
}
