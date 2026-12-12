# 发布前自检：在仓库根运行 pwsh -NoProfile -File scripts/preflight.ps1 [-SkipFrontend] [-SkipGui]
# 会打印每一条执行的命令并原样透传输出；最后把跨平台 CLI（Windows / Linux / macOS）与
# Windows 桌面端及 checksums.txt 构建到 build/bin/，全部通过说明可以发布（见 README.md）。
[CmdletBinding()]
param(
    [switch]$SkipFrontend,
    [switch]$SkipGui
)

$ErrorActionPreference = "Continue"
# 让中文输出按 UTF-8 写入管道/终端，避免在 git-bash 或重定向里变成乱码。
$OutputEncoding = [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)

$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
$frontend = Join-Path $root "studio/frontend"
$onWindows = ($PSVersionTable.PSEdition -eq "Desktop") -or ($IsWindows -eq $true)
$onMacOS = ($IsMacOS -eq $true)

$failures = [System.Collections.Generic.List[string]]::new()
$skips = [System.Collections.Generic.List[string]]::new()
$version = ""

function Write-Step([string]$Text) { Write-Host ""; Write-Host "== $Text" }
function Write-Ok([string]$Text) { Write-Host "   ok    $Text" }
function Write-Info([string]$Text) { Write-Host "   ..    $Text" }
function Write-Skip([string]$Text) { Write-Host "   skip  $Text"; $script:skips.Add($Text) }
function Write-Fail([string]$Text) { Write-Host "   FAIL  $Text"; $script:failures.Add($Text) }

function Get-Relative([string]$Path) {
    if ($Path.StartsWith($script:root)) {
        $relative = $Path.Substring($script:root.Length).TrimStart("\", "/")
        if (-not $relative) { return "." }
        return $relative.Replace("\", "/")
    }
    return $Path
}

function Initialize-TempDirs {
    $tmp = Join-Path $script:root ".temp/tmp"
    $goCache = Join-Path $script:root ".temp/go-cache"
    $npmCache = Join-Path $script:root ".temp/npm-cache"
    foreach ($name in @("TEMP", "TMP", "TMPDIR", "GOTMPDIR")) {
        Set-Item "Env:$name" $tmp
    }
    $env:GOCACHE = $goCache
    $env:npm_config_cache = $npmCache
    New-Item -ItemType Directory -Force -Path $tmp, $goCache, $npmCache, (Join-Path $script:root "build/bin") | Out-Null
}

function Get-WorktreeSnapshot {
    if (-not (Get-Command git -ErrorAction SilentlyContinue)) { return $null }
    $lines = git -C $script:root status --porcelain --untracked-files=all 2>$null
    if ($LASTEXITCODE -ne 0) { return $null }
    return ($lines -join "`n")
}

# 找 wails CLI：优先 GOPATH/bin（go install 的默认位置），再退回 PATH。
function Find-Wails {
    $gopath = $null
    try { $gopath = (& go env GOPATH 2>$null | Select-Object -First 1) } catch { $gopath = $null }
    if ($gopath) {
        foreach ($candidate in @((Join-Path $gopath.Trim() "bin/wails.exe"), (Join-Path $gopath.Trim() "bin/wails"))) {
            if (Test-Path -LiteralPath $candidate) { return $candidate }
        }
    }
    $command = Get-Command wails -ErrorAction SilentlyContinue
    if ($command) { return $command.Source }
    return $null
}

function Get-ExpectedWailsVersion {
    $ver = (& go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2 2>$null | Select-Object -First 1)
    if ($LASTEXITCODE -eq 0 -and $ver) { return $ver.Trim() }
    return "v2.17.0"
}

# 打印要执行的命令，原样执行（输出直接透传到终端），再按退出码给结论。
function Invoke-Tool([string]$Label, [string]$Directory, [string]$Display, [scriptblock]$Action) {
    $relative = Get-Relative $Directory
    Write-Host ""
    if ($relative -eq ".") {
        Write-Host "   `$ $Display"
    } else {
        Write-Host "   `$ (cd $relative) $Display"
    }
    Push-Location $Directory
    try {
        $global:LASTEXITCODE = 0
        & $Action 2>&1 | ForEach-Object { Write-Host $_ }
        $code = $LASTEXITCODE
    } finally {
        Pop-Location
    }
    if ($code -eq 0) { Write-Ok $Label } else { Write-Fail $Label }
    return ($code -eq 0)
}

function Invoke-GoBuild([string]$Label, [string]$TargetOS, [string]$TargetArch, [string]$OutputRel) {
    $display = "GOOS=$TargetOS GOARCH=$TargetArch CGO_ENABLED=0 go build -trimpath -ldflags `"-s -w -X main.Version=$script:version`" -o $OutputRel ./cmd/ega"
    $outputPath = Join-Path $script:root $OutputRel
    return Invoke-Tool $Label $script:root $display {
        $saved = @{
            GOOS = $env:GOOS
            GOARCH = $env:GOARCH
            CGO_ENABLED = $env:CGO_ENABLED
        }
        try {
            $env:GOOS = $TargetOS
            $env:GOARCH = $TargetArch
            $env:CGO_ENABLED = "0"
            go build -trimpath -ldflags "-s -w -X main.Version=$script:version" -o $outputPath ./cmd/ega
        } finally {
            $env:GOOS = $saved.GOOS
            $env:GOARCH = $saved.GOARCH
            $env:CGO_ENABLED = $saved.CGO_ENABLED
        }
    }
}

Initialize-TempDirs
$beforeSnapshot = Get-WorktreeSnapshot

Write-Step "版本信息"
$versionFile = Join-Path $root "VERSION"
if (-not (Test-Path -LiteralPath $versionFile)) {
    Write-Fail "缺少 VERSION 文件"
} else {
    $version = (Get-Content -Raw -LiteralPath $versionFile).Trim()
    if ($version -match "^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$") {
        Write-Ok "VERSION = $version"
    } else {
        Write-Fail "VERSION 不是合法的版本号：$version"
    }
}
$changelog = Get-Content -Raw -LiteralPath (Join-Path $root "CHANGELOG.md") -ErrorAction SilentlyContinue
if ($version -and $changelog -and ($changelog -match ("(?m)^## " + [regex]::Escape($version) + "(?:\s|$)"))) {
    Write-Ok "CHANGELOG.md 有 $version 的条目"
} else {
    Write-Fail "CHANGELOG.md 缺少 '## $version' 条目"
}

Write-Step "Go"
$null = Invoke-Tool "go mod verify" $root "go mod verify" { go mod verify }

Write-Host ""
Write-Host "   `$ gofmt -l cmd/ internal/ studio/"
$goFiles = Get-ChildItem -Path (Join-Path $root "cmd"), (Join-Path $root "internal"), (Join-Path $root "studio") -Recurse -Filter "*.go" -File
$unformatted = if ($goFiles) { & gofmt -l ($goFiles | ForEach-Object { $_.FullName }) } else { @() }
if ($LASTEXITCODE -ne 0) {
    Write-Fail "gofmt 执行失败"
} elseif ($unformatted) {
    Write-Fail "gofmt 有未格式化文件"
    $unformatted | ForEach-Object { Write-Host "         $(Get-Relative $_)" }
} else {
    Write-Ok "gofmt 干净"
}

$null = Invoke-Tool "go vet" $root "go vet ./..." { go vet ./... }
$null = Invoke-Tool "go test" $root "go test ./..." { go test ./... }

Write-Step "CLI 构建"
$winOk = Invoke-GoBuild "构建 Windows amd64 CLI" "windows" "amd64" "build/bin/ega-windows-amd64.exe"
$linuxOk = Invoke-GoBuild "构建 Linux amd64 CLI" "linux" "amd64" "build/bin/ega-linux-amd64"
$darwinOk = Invoke-GoBuild "构建 macOS arm64 CLI" "darwin" "arm64" "build/bin/ega-darwin-arm64"

$hostCli = if ($onWindows) {
    Join-Path $root "build/bin/ega-windows-amd64.exe"
} elseif ($onMacOS) {
    Join-Path $root "build/bin/ega-darwin-arm64"
} else {
    Join-Path $root "build/bin/ega-linux-amd64"
}
$hostCliRel = Get-Relative $hostCli
if (Test-Path -LiteralPath $hostCli) {
    Write-Host ""
    Write-Host "   `$ ./$hostCliRel version"
    $verOut = (& $hostCli version 2>&1 | Out-String).Trim()
    $verCode = $LASTEXITCODE
    if ($verOut) { Write-Host $verOut }
    if ($verCode -ne 0) {
        Write-Fail "$hostCliRel version 执行失败"
    } elseif ($version -and ($verOut -notmatch [regex]::Escape($version))) {
        Write-Fail "$hostCliRel version 输出与 VERSION ($version) 不一致：$verOut"
    } else {
        Write-Ok "$hostCliRel version 校验通过"
    }
} elseif (($onWindows -and $winOk) -or ($onMacOS -and $darwinOk) -or (-not $onWindows -and -not $onMacOS -and $linuxOk)) {
    Write-Fail "未找到构建产物：$hostCliRel"
}

Write-Step "前端"
if ($SkipFrontend) {
    Write-Skip "前端构建（-SkipFrontend）"
} else {
    if (-not (Test-Path -LiteralPath (Join-Path $frontend "node_modules"))) {
        Write-Info "首次运行，先安装前端依赖"
        $null = Invoke-Tool "npm ci" $root "npm --prefix studio/frontend ci" { npm --prefix studio/frontend ci }
    }
    $null = Invoke-Tool "npm run build（vue-tsc + vite）" $root "npm --prefix studio/frontend run build" { npm --prefix studio/frontend run build }
}

Write-Step "GUI（Windows 桌面端）"
$wails = Find-Wails
$wailsVersion = Get-ExpectedWailsVersion
if ($SkipFrontend -or $SkipGui) {
    Write-Skip "GUI 构建（-SkipFrontend/-SkipGui）"
} elseif (-not $onWindows) {
    Write-Skip "GUI 构建（当前非 Windows 平台，桌面端发布目标为 Windows amd64）"
} elseif (-not $wails) {
    Write-Fail "找不到 wails（go install github.com/wailsapp/wails/v2/cmd/wails@$wailsVersion）"
} else {
    $frontendDist = Join-Path $root ".temp/frontend"
    if (-not (Test-Path -LiteralPath $frontendDist)) {
        Write-Fail "缺少前端构建输出 .temp/frontend，无法组装 Wails 工程"
    } else {
        $stage = Join-Path $root ".temp/studio"
        try {
            if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
            New-Item -ItemType Directory -Force -Path (Join-Path $stage "frontend"), (Join-Path $stage "build") | Out-Null
            Copy-Item -LiteralPath (Join-Path $root "go.mod"), (Join-Path $root "go.sum"), (Join-Path $root "studio/wails.json") -Destination $stage
            Get-ChildItem -Path (Join-Path $root "studio") -File -Filter "*.go" |
                Where-Object { $_.Name -notlike "*_test.go" } |
                Copy-Item -Destination $stage
            Copy-Item -Path (Join-Path $root "internal") -Destination (Join-Path $stage "internal") -Recurse -Exclude "*_test.go"
            Copy-Item -Path $frontendDist -Destination (Join-Path $stage "frontend/dist") -Recurse
            Copy-Item -LiteralPath (Join-Path $root "build/appicon.png") -Destination (Join-Path $stage "build")
            Copy-Item -Path (Join-Path $root "build/windows") -Destination (Join-Path $stage "build/windows") -Recurse
            Write-Ok "组装 .temp/studio 打包工程"
        } catch {
            Write-Fail "组装 .temp/studio 打包工程失败：$_"
        }

        if (Test-Path -LiteralPath (Join-Path $stage "wails.json")) {
            $null = Invoke-Tool "wails build" $stage "wails build -s -m -nosyncgomod -nocolour -ldflags `"-X main.Version=$script:version`"" {
                & $script:wails build -s -m -nosyncgomod -nocolour -ldflags "-X main.Version=$script:version"
            }
            $guiStaged = Join-Path $stage "build/bin/ega-studio.exe"
            $guiTarget = Join-Path $root "build/bin/ega-studio-windows-amd64.exe"
            if (-not (Test-Path -LiteralPath $guiStaged)) {
                Write-Fail "wails build 没有产出 .temp/studio/build/bin/ega-studio.exe"
            } else {
                try {
                    Copy-Item -LiteralPath $guiStaged -Destination $guiTarget -Force
                    Write-Ok ("输出 build/bin/ega-studio-windows-amd64.exe（{0:N0} B）" -f (Get-Item -LiteralPath $guiTarget).Length)
                } catch {
                    Write-Fail "复制 build/bin/ega-studio-windows-amd64.exe 失败（先退出正在运行的 ega-studio.exe）：$_"
                }
            }
        }
    }
}

Write-Step "校验清单"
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

$checksumNames = @(
    "ega-darwin-arm64",
    "ega-linux-amd64",
    "ega-studio-windows-amd64.exe",
    "ega-windows-amd64.exe"
)
$checksumLines = [System.Collections.Generic.List[string]]::new()
foreach ($name in $checksumNames) {
    $assetPath = Join-Path $root "build/bin/$name"
    if (Test-Path -LiteralPath $assetPath -PathType Leaf) {
        try {
            $hash = Get-Sha256Hex $assetPath
            if ($hash -notmatch "^[0-9a-f]{64}$") { throw "无效的 SHA-256 输出：$hash" }
            $checksumLines.Add("$hash  $name")
        } catch {
            Write-Fail "计算 $name 的 SHA-256 失败：$_"
        }
    }
}
if ($checksumLines.Count -gt 0) {
    $checksumFile = Join-Path $root "build/bin/checksums.txt"
    [System.IO.File]::WriteAllText($checksumFile, ($checksumLines -join "`n") + "`n", [System.Text.UTF8Encoding]::new($false))
    Write-Ok "生成 build/bin/checksums.txt（$($checksumLines.Count) 项）"
} else {
    Write-Fail "没有可写入 checksums.txt 的构建产物"
}

$afterSnapshot = Get-WorktreeSnapshot
if ($null -ne $beforeSnapshot -and $null -ne $afterSnapshot) {
    Write-Host ""
    if ($afterSnapshot -eq $beforeSnapshot) {
        Write-Ok "构建过程未污染工作区"
    } else {
        Write-Fail "构建过程产生了额外的工作区改动"
        $afterSnapshot -split "`n" | Where-Object { $_ } | ForEach-Object { Write-Host "         $_" }
    }
}

Write-Host ""
Write-Host "== 结果"
Write-Host "   版本：$version"
Write-Host "   跳过：$($skips.Count) 项"
foreach ($item in $skips) { Write-Host "         - $item" }
if ($failures.Count -eq 0) {
    Write-Host "   失败：0 项"
    Write-Host ""
    Write-Host "通过。产物与 checksums.txt 已输出到 build/bin/，提交改动后可发布："
    Write-Host "     pwsh -NoProfile -File scripts/release.ps1"
    exit 0
}
Write-Host "   失败：$($failures.Count) 项"
foreach ($item in $failures) { Write-Host "         - $item" }
exit 1
