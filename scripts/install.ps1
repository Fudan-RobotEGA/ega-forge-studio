# EGA Forge Studio Windows 一键安装脚本（兼容 PowerShell 5.1 与 PowerShell 7+）
#
# 一行安装：
#   irm https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.ps1 | iex
#
# 常用环境变量（irm | iex 模式下生效）：
#   $env:EGA_VERSION = "v0.5.0"      指定安装版本（默认安装最新正式版）
#   $env:EGA_CLI_ONLY = "1"          仅安装 CLI，跳过桌面端 ega-studio
#   $env:EGA_HOME = "C:\path\.ega"   自定义安装根目录（默认 $HOME\.ega）
#   $env:EGA_NO_MODIFY_PATH = "1"    不修改用户环境变量 Path
param(
    [string]$Version = "",
    [switch]$CliOnly,
    [switch]$NoModifyPath,
    [switch]$Help
)

$ErrorActionPreference = "Stop"
$OutputEncoding = [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch {
    # PowerShell 7+ 默认已启用现代 TLS。
}

$Repo = "Fudan-RobotEGA/ega-forge-studio"
$ApiBase = if ($env:EGA_API_BASE) { $env:EGA_API_BASE.TrimEnd("/") } else { "https://api.github.com/repos/$Repo" }
$ReleaseBase = if ($env:EGA_RELEASE_BASE) { $env:EGA_RELEASE_BASE.TrimEnd("/") } else { "https://github.com/$Repo/releases/download" }

if (-not $Version -and $env:EGA_VERSION) { $Version = $env:EGA_VERSION }
if (-not $CliOnly -and $env:EGA_CLI_ONLY -eq "1") { $CliOnly = $true }
if (-not $NoModifyPath -and $env:EGA_NO_MODIFY_PATH -eq "1") { $NoModifyPath = $true }

function Show-Usage {
    Write-Host @'
EGA Forge Studio Windows 安装脚本

Usage:
  irm https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.ps1 | iex
  pwsh -NoProfile -File scripts/install.ps1 [-Version v0.5.0] [-CliOnly] [-NoModifyPath]

默认安装位置：
  CLI    : %USERPROFILE%\.ega\cli\ega.exe（自动加入用户 Path，全局可用 ega）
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
    $url = "$ApiBase/releases/latest"
    try {
        $resp = Invoke-RestMethod -Uri $url -Headers (Get-RequestHeaders) -UseBasicParsing
    } catch {
        Fail "无法获取最新版本（$url）：$($_.Exception.Message)"
    }
    if (-not $resp -or -not $resp.tag_name) {
        Fail "GitHub API 返回缺少 tag_name（$url）"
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
        Fail "下载失败（$Url）：$($_.Exception.Message)"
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
        Fail "checksums.txt 中缺少 $AssetName 的 SHA-256 记录"
    }
    $expected = $Matches[1].ToLowerInvariant()
    $actual = Get-Sha256Hex $FilePath
    if ($actual -ne $expected) {
        Fail "$AssetName SHA-256 校验失败（期望 $expected，实际 $actual）"
    }
}

function Assert-WindowsExecutable([string]$FilePath, [string]$AssetName) {
    $info = Get-Item -LiteralPath $FilePath
    if ($info.Length -lt 1048576) {
        Fail "$AssetName 文件过小（$($info.Length) B），可能不是有效的发布资产"
    }
    $stream = [System.IO.File]::OpenRead($FilePath)
    try {
        $buf = New-Object byte[] 2
        $read = $stream.Read($buf, 0, 2)
        if ($read -ne 2 -or $buf[0] -ne 0x4D -or $buf[1] -ne 0x5A) {
            Fail "$AssetName 不是有效的 Windows 可执行文件（缺少 MZ 头）"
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
        Fail "运行暂存 CLI version 失败：$($_.Exception.Message)"
    }
    if ($versionExitCode -ne 0) {
        Fail "运行暂存 CLI version 失败：$versionOutput"
    }
    $firstLine = (($versionOutput -split "`n")[0]).Trim()
    $pattern = "^EGA\s+.*(?:\s)v?" + [regex]::Escape($ExpectedVersion) + "(?:\s|$)"
    if ($firstLine -notmatch $pattern) {
        Fail "暂存 CLI 版本与目标版本 $ExpectedVersion 不一致：$versionOutput"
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
            Fail "无法替换 $TargetPath（请先关闭正在运行的 $Label）：$($_.Exception.Message)"
        }
    }
    try {
        Move-Item -LiteralPath $StagedPath -Destination $TargetPath -Force
    } catch {
        if (Test-Path -LiteralPath $backup) {
            Move-Item -LiteralPath $backup -Destination $TargetPath -Force -ErrorAction SilentlyContinue
        }
        Fail "安装 $TargetPath 失败：$($_.Exception.Message)"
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
        Ok "用户 Path 已包含 $Directory"
    } else {
        $updated = if ($userPath) { "$userPath;$Directory" } else { $Directory }
        [Environment]::SetEnvironmentVariable("Path", $updated, "User")
        Ok "已将 $Directory 加入用户 Path"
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
    # 架构校验（当前 Windows 发布目标为 amd64）。
    $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    if (-not [Environment]::Is64BitOperatingSystem -or $arch -ne "AMD64") {
        Fail "当前仅提供 Windows amd64 资产，检测到系统架构：$arch"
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

    Step "确定安装版本"
    if ($Version) {
        $Tag = if ($Version.StartsWith("v")) { $Version.Trim() } else { "v$($Version.Trim())" }
    } else {
        $Tag = Get-LatestTag
    }
    Ok "目标版本：$Tag"

    $checksumFile = Join-Path $cliCache "checksums.txt"
    $cliStaged = Join-Path $cliCache "ega-windows-amd64.tmp.exe"
    $studioStaged = Join-Path $studioCache "ega-studio-windows-amd64.exe.tmp"

    try {
        Step "下载校验清单"
        $checksumUrl = "$ReleaseBase/$Tag/checksums.txt"
        Info $checksumUrl
        Invoke-Download $checksumUrl $checksumFile
        $checksumText = [System.IO.File]::ReadAllText($checksumFile, [System.Text.UTF8Encoding]::new($false))
        Ok "checksums.txt 已就绪"

        Step "安装 ega CLI"
        $cliAsset = "ega-windows-amd64.exe"
        $cliUrl = "$ReleaseBase/$Tag/$cliAsset"
        Info $cliUrl
        Invoke-Download $cliUrl $cliStaged
        Assert-Checksum $cliStaged $cliAsset $checksumText
        Assert-WindowsExecutable $cliStaged $cliAsset
        Assert-CLIVersion $cliStaged ($Tag -replace '^v', '')
        $cliTarget = Join-Path $cliDir "ega.exe"
        Install-Binary $cliStaged $cliTarget "ega.exe"
        Ok "已安装 $cliTarget"

        if (-not $CliOnly) {
            Step "安装 EGA Studio 桌面端"
            $studioAsset = "ega-studio-windows-amd64.exe"
            $studioUrl = "$ReleaseBase/$Tag/$studioAsset"
            Info $studioUrl
            Invoke-Download $studioUrl $studioStaged
            Assert-Checksum $studioStaged $studioAsset $checksumText
            Assert-WindowsExecutable $studioStaged $studioAsset
            $studioTarget = Join-Path $studioDir "ega-studio.exe"
            Install-Binary $studioStaged $studioTarget "ega-studio.exe"
            # 与 CLI 共用发布标签，仅在桌面端安装成功后写入。
            [System.IO.File]::WriteAllText((Join-Path $studioDir "VERSION"), "$Tag`n", [System.Text.UTF8Encoding]::new($false))
            Ok "已安装 $studioTarget"
        }
    } finally {
        Remove-Item -LiteralPath $checksumFile, $cliStaged, $studioStaged -Force -ErrorAction SilentlyContinue
    }

    Step "配置环境变量"
    if ($NoModifyPath) {
        Info "已跳过修改 Path（-NoModifyPath / EGA_NO_MODIFY_PATH=1）"
    } else {
        Add-UserPath $cliDir
    }

    Write-Host ""
    Write-Host "安装完成！" -ForegroundColor Green
    Write-Host "  CLI    : $(Join-Path $cliDir 'ega.exe')"
    if (-not $CliOnly) {
        Write-Host "  Studio : $(Join-Path $studioDir 'ega-studio.exe')"
    }
    Write-Host ""
    Write-Host "当前终端已可直接运行 ega；其他已打开的终端请重开窗口后生效。"
} catch {
    Write-Host "错误：$($_.Exception.Message)" -ForegroundColor Red
    if ($PSCommandPath) { exit 1 }
}
