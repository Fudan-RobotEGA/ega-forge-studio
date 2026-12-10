[CmdletBinding()]
param(
    [string]$Tag,
    [switch]$SkipPreflight,
    [switch]$DryRun,
    [switch]$Help
)

# 独立发布一个版本：校验分支与工作区、跑 preflight、打标签推送，
# 并在 Fudan-RobotEGA/ega-forge-studio 创建 Release 上传 CLI 与 Windows 桌面端资产。

$ErrorActionPreference = "Stop"
$OutputEncoding = [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$Root = Split-Path -Parent $ScriptDir
$Repo = "Fudan-RobotEGA/ega-forge-studio"
$Assets = @(
    @{ Name = "ega-windows-amd64.exe"; Path = "build/bin/ega-windows-amd64.exe" }
    @{ Name = "ega-linux-amd64"; Path = "build/bin/ega-linux-amd64" }
    @{ Name = "ega-darwin-arm64"; Path = "build/bin/ega-darwin-arm64" }
    @{ Name = "ega-studio-windows-amd64.exe"; Path = "build/bin/ega-studio-windows-amd64.exe" }
    @{ Name = "checksums.txt"; Path = "build/bin/checksums.txt" }
    @{ Name = "install.ps1"; Path = "scripts/install.ps1" }
    @{ Name = "install.sh"; Path = "scripts/install.sh" }
)

function Show-Usage {
    Write-Host @'
EGA Forge Studio 版本发布

Usage:
  pwsh -NoProfile -File scripts/release.ps1                 发布 VERSION 对应的版本
  pwsh -NoProfile -File scripts/release.ps1 -Tag v0.5.0     指定标签（必须与 VERSION 一致）
  pwsh -NoProfile -File scripts/release.ps1 -SkipPreflight  跳过 preflight（产物已构建好）
  pwsh -NoProfile -File scripts/release.ps1 -DryRun         检查并预演发布；不构建、不打标签、不上传
  pwsh -NoProfile -File scripts/release.ps1 -Help           显示本帮助

步骤：检查本仓库版本、CHANGELOG、工作区、标签和 Release；跑 preflight 构建产物到
build/bin/；给当前提交打标签并推送 origin；创建 GitHub Release 并上传资产；
验证公开匿名下载。
-DryRun 会执行本地与远端状态检查，但不会构建、打标签或上传。
'@
}

if ($Help) { Show-Usage; exit 0 }

function Fail {
    param([string]$Message)
    Write-Host "错误: $Message" -ForegroundColor Red
    exit 1
}

function Step {
    param([string]$Title)
    Write-Host ""
    Write-Host "== $Title" -ForegroundColor Cyan
}

function Run {
    param([string]$File, [string[]]$Arguments)
    $display = "$File $($Arguments -join ' ')"
    if ($DryRun) { Write-Host "[dry-run] $display"; return }
    & $File @Arguments
    if ($LASTEXITCODE -ne 0) { Fail "$display 失败（退出码 $LASTEXITCODE）" }
}

function Get-GitText {
    param([string[]]$Arguments)
    $output = & git -C $Root @Arguments
    if ($LASTEXITCODE -ne 0) { Fail "git $($Arguments -join ' ') 失败；请检查仓库、网络与权限" }
    return ($output -join "`n").Trim()
}

# 两次检查使用同一提交，防止构建期间切换分支或产生文件改动。
function Assert-PublishState {
    $branch = Get-GitText @("rev-parse", "--abbrev-ref", "HEAD")
    if ($branch -ne "main") { Fail "只能在 main 分支上发布（当前：$branch）" }
    if ((Get-GitText @("rev-parse", "HEAD")) -ne $Commit) {
        Fail "当前提交在检查期间发生变化；请重新运行发布"
    }
    $dirty = Get-GitText @("status", "--porcelain", "--untracked-files=all")
    if ($dirty) { Fail "工作区有未提交改动；请先处理：`n$dirty" }
}

function Assert-ReleaseAvailable {
    & git -C $Root show-ref --verify --quiet "refs/tags/$Tag"
    $code = $LASTEXITCODE
    if ($code -eq 0) { Fail "本地已有标签 $Tag" }
    if ($code -ne 1) { Fail "无法检查本地标签 $Tag" }

    & git -C $Root ls-remote --exit-code --tags origin "refs/tags/$Tag" | Out-Null
    $code = $LASTEXITCODE
    if ($code -eq 0) { Fail "origin 远端已有标签 $Tag" }
    if ($code -ne 2) { Fail "无法检查 origin 的标签；请检查网络与权限" }

    & gh api "repos/$Repo" --silent
    if ($LASTEXITCODE -ne 0) { Fail "无法访问 $Repo；请检查网络与 GitHub 权限" }

    $prevErrPref = $ErrorActionPreference
    $ErrorActionPreference = "Continue"
    try {
        $response = & gh api --include "repos/$Repo/releases/tags/$Tag" 2>&1 | Out-String
        $code = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $prevErrPref
    }
    if ($code -eq 0) { Fail "$Repo 已有 Release $Tag" }
    if ($response -notmatch '(?m)^HTTP/\S+\s+404(?:\s|$)') {
        Fail "无法检查 $Repo 的 Release；请检查网络与权限：$response"
    }
}

# Get-AnonymousSize 量一个公开下载地址的字节数，不带凭据。
#
# 先用 Invoke-WebRequest：.NET 会用注册表与 PAC 里的系统代理设置，本机开着
# 代理时那条路是通的，而且只发一个 HEAD 请求。curl 退居兜底——它不读系统
# 代理，直连不通时要等连接超时才失败。
function Get-AnonymousSize {
    param([string]$Url)
    try {
        $response = Invoke-WebRequest -Uri $Url -Method Head -UseBasicParsing
        $length = $response.Headers["Content-Length"]
        if ($length) { return "$length".Trim() }
    } catch {
        # 落到下面的 curl 兜底
    }
    $curl = Get-Command curl.exe -ErrorAction SilentlyContinue
    if ($curl) {
        $size = & curl.exe -fsSL -o NUL -w "%{size_download}" $Url
        if ($LASTEXITCODE -eq 0) { return "$size".Trim() }
    }
    return $null
}

Push-Location $Root
try {
    $tmpDir = Join-Path $Root ".temp/tmp"
    New-Item -ItemType Directory -Force -Path $tmpDir | Out-Null

    if (-not (Test-Path -LiteralPath "VERSION")) { Fail "缺少 VERSION" }
    $version = (Get-Content -LiteralPath "VERSION" -Raw).Trim()
    if ($version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+$') { Fail "VERSION 不是 x.y.z 形式：$version" }
    if (-not $Tag) { $Tag = "v$version" }
    if ($Tag -ne "v$version") { Fail "标签 $Tag 与 VERSION $version 不一致；先改 VERSION 或改用 v$version" }

    if (-not (Get-Command git -ErrorAction SilentlyContinue)) { Fail "找不到 Git" }
    if (-not (Get-Command gh -ErrorAction SilentlyContinue)) { Fail "找不到 gh；发布需要 GitHub CLI" }

    $Commit = Get-GitText @("rev-parse", "HEAD")
    Assert-PublishState

    if (-not (Test-Path -LiteralPath "CHANGELOG.md")) { Fail "缺少 CHANGELOG.md" }
    $section = New-Object 'System.Collections.Generic.List[string]'
    $inside = $false
    foreach ($line in Get-Content -LiteralPath "CHANGELOG.md" -Encoding UTF8) {
        if ($inside) {
            if ($line.StartsWith("## ")) { break }
            $section.Add($line)
            continue
        }
        if ($line -eq "## $version" -or $line.StartsWith("## $version ")) { $inside = $true }
    }
    $notes = ($section -join "`n").Trim()
    if (-not $notes) { Fail "CHANGELOG.md 里没有 ## $version 段" }
    $notes += "`n`n## 源码版本`n`n- Commit：$Commit"

    Step "检查标签与 Release（$Repo）"
    Assert-ReleaseAvailable

    if ($SkipPreflight) {
        Step "跳过 preflight"
    } else {
        Step "运行 preflight"
        if ($DryRun) {
            Run "pwsh" @("-NoProfile", "-File", (Join-Path $ScriptDir "preflight.ps1"))
        } else {
            try {
                & (Join-Path $ScriptDir "preflight.ps1")
            } catch {
                Fail "preflight 失败：$($_.Exception.Message)"
            }
            if ($LASTEXITCODE -and $LASTEXITCODE -ne 0) { Fail "preflight 失败（退出码 $LASTEXITCODE）" }
        }
    }

    $assetPaths = @()
    foreach ($asset in $Assets) {
        $assetPaths += $asset.Path
        if (-not $DryRun -or $SkipPreflight) {
            if (-not (Test-Path -LiteralPath $asset.Path -PathType Leaf) -or (Get-Item -LiteralPath $asset.Path).Length -eq 0) {
                Fail "缺少或为空：$($asset.Path)；preflight 会在 build/bin/ 下构建它"
            }
        }
    }
    if (-not $DryRun -or $SkipPreflight) {
        $checksumText = Get-Content -LiteralPath "build/bin/checksums.txt" -Raw
        foreach ($asset in $Assets) {
            if ($asset.Name -in @("checksums.txt", "install.ps1", "install.sh")) { continue }
            if ($checksumText -notmatch ("(?m)^[0-9a-f]{64}  " + [regex]::Escape($asset.Name) + "$")) {
                Fail "build/bin/checksums.txt 缺少 $($asset.Name) 的 SHA-256 记录；请重新运行 preflight"
            }
        }
    }

    if (-not $DryRun -and -not $SkipPreflight) {
        Step "正式发布前再次检查工作区"
        Assert-PublishState
    }

    $notesFile = Join-Path $tmpDir "release-notes-$Tag.md"
    [System.IO.File]::WriteAllText($notesFile, $notes + "`n", [System.Text.UTF8Encoding]::new($false))
    try {
        Step "推送 main 并给当前提交打标签"
        Run "git" @("push", "origin", "main")
        Run "git" @("tag", "-a", $Tag, $Commit, "-m", $Tag)
        Run "git" @("push", "origin", "refs/tags/${Tag}:refs/tags/${Tag}")

        Step "创建 Release"
        Run "gh" (@("release", "create", $Tag, "--repo", $Repo, "--verify-tag", "--title", $Tag, "--notes-file", $notesFile) + $assetPaths)
    } finally {
        Remove-Item -LiteralPath $notesFile -Force -ErrorAction SilentlyContinue
    }

    if ($DryRun) {
        Step "dry-run 结束，未构建、未创建标签或上传发布"
        exit 0
    }

    Step "验证公开下载"
    foreach ($asset in $Assets) {
        $url = "https://github.com/$Repo/releases/download/$Tag/$($asset.Name)"
        $expected = (Get-Item -LiteralPath $asset.Path).Length
        $actual = Get-AnonymousSize $url
        if ($null -eq $actual) {
            Fail "匿名下载 $url 失败（curl 与 Invoke-WebRequest 都不通；检查网络或代理）"
        }
        if ("$actual" -ne "$expected") { Fail "匿名下载 $url 大小不符（期望 $expected，实际 $actual）" }
        Write-Host "   $($asset.Name) $actual B 可匿名下载"
    }

    Step "完成：$Tag 已发布到 $Repo"
} finally {
    Pop-Location
}
