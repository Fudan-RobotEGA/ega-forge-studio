# EGA Forge Studio

EGA Forge 上位机源码与二进制发布仓库，包含命令行工具 **ega** 和 Windows 桌面端
**ega-studio**（Go + Wails v2 + Vue 3）。CLI 提供配置校验与生成、串口调试、变量读写、
Bench 数据采集与分析、固件构建及更新；桌面端提供日志、曲线、变量、连接、配置和状态机编辑。

固件仓库 `Fudan-RobotEGA/EGA-Forge` 通过 `_tools/studio` 子模块引用本仓库。
Studio 可以独立克隆、编译和测试，操作机器人项目时再指定固件工程。

## 项目结构

```text
src/
  core/                 config、protocol、transport、session、daq、bench 共享能力
  cli/                  main.go、root.go：CLI 入口和命令装配
    commands/           子命令及其执行逻辑
    utils/              共用选项、连接、输出、进度、进程和 Release 辅助
  studio/               Wails 入口和桌面 Go 代码
    frontend/           Vue 前端及组件
tests/                  按原模块分组的 Go 测试
  data/                 project 样例、golden 基线和 config 校验样例
scripts/                预留目录，当前仅保留 .gitkeep
build/                  构建资源和最终二进制
.temp/                  缓存、测试临时文件、前端输出和 Wails 打包工程（Git 忽略）
```

根目录保留一份 `go.mod`。CLI 和桌面端共用 `src/core`；桌面端仍以 `main.App`
向前端提供 Wails 绑定。构建和测试直接使用下面的命令。

## 开发环境

- Go 1.26+
- Windows 开发命令：PowerShell 7+
- 桌面端：Node.js 24+、npm、与 `go.mod` 一致的 Wails v2 CLI
- Windows 桌面端运行：Microsoft Edge WebView2 Runtime
- 固件构建、烧录：另按固件仓库说明安装 CMake、Ninja、ARM GCC、OpenOCD

以下 PowerShell 命令均从仓库根目录执行。先设置当前终端的临时目录：

```powershell
$repo = (Get-Location).Path
$tmp = Join-Path $repo '.temp/tmp'
foreach ($name in @('TEMP', 'TMP', 'TMPDIR', 'GOTMPDIR')) { Set-Item "Env:$name" $tmp }
$env:GOCACHE = Join-Path $repo '.temp/go-cache'
$env:npm_config_cache = Join-Path $repo '.temp/npm-cache'
New-Item -ItemType Directory -Force $tmp, $env:GOCACHE, $env:npm_config_cache, 'build/bin' | Out-Null
```

安装匹配的 Wails CLI：

```powershell
$wailsVersion = go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2
go install "github.com/wailsapp/wails/v2/cmd/wails@$wailsVersion"
wails version
wails doctor
```

## 构建

### Windows CLI

```powershell
go build -trimpath -o build/bin/ega.exe ./src/cli
```

### 前端

```powershell
npm --prefix src/studio/frontend ci
npm --prefix src/studio/frontend run build
```

Vite 将构建输出写入 `.temp/frontend/`，缓存写入 `.temp/vite-cache/`。
独立界面热更新使用 `npm --prefix src/studio/frontend run dev`；调用 Go 方法时需运行 Wails 宿主。

### Windows 桌面端

先完成前端构建，再在 `.temp/studio/` 组装 Wails 打包工程：

```powershell
$stage = Join-Path $repo '.temp/studio'
if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
New-Item -ItemType Directory -Force "$stage/src", "$stage/frontend", "$stage/build" | Out-Null
Copy-Item go.mod, go.sum $stage
Copy-Item src/studio/*.go, src/studio/wails.json $stage
Copy-Item src/core "$stage/src/core" -Recurse
Copy-Item .temp/frontend "$stage/frontend/dist" -Recurse
Copy-Item build/appicon.png "$stage/build"
Copy-Item build/windows "$stage/build/windows" -Recurse
Push-Location $stage
try {
    wails build -s -m -nosyncgomod -nocolour
    if ($LASTEXITCODE -ne 0) { throw 'Wails 构建失败' }
} finally {
    Pop-Location
}
Copy-Item "$stage/build/bin/ega-studio.exe" build/bin/ega-studio.exe -Force
```

Windows 最终产物为 `build/bin/ega.exe` 和 `build/bin/ega-studio.exe`。
Wails 生成的绑定、平台资源、`.syso` 和中间文件均留在 `.temp/studio/`。
源码中的 `frontend/dist/.gitkeep` 用于源码检出时的 embed 检查；打包时嵌入上面构建的真实前端资源。

### Linux CLI

```bash
mkdir -p .temp/tmp .temp/go-cache build/bin
TMPDIR="$PWD/.temp/tmp" GOTMPDIR="$PWD/.temp/tmp" GOCACHE="$PWD/.temp/go-cache" \
  go build -trimpath -o build/bin/ega ./src/cli
```

Linux 桌面端的系统依赖与打包流程另行验证，当前桌面端发布目标为 Windows amd64。

## 与固件工程配合

CLI 用 `--root` 指定固件根目录，也可从当前目录向上查找 `CMakeLists.txt`：

```powershell
$forge = (Resolve-Path ../EGA-Forge).Path
./build/bin/ega.exe --root $forge --no-update-check config check robot
./build/bin/ega.exe --root $forge --no-update-check generated check --all

# GUI 从当前目录或可执行文件目录向上查找固件工程。
$studio = (Resolve-Path ./build/bin/ega-studio.exe).Path
Push-Location $forge
try { & $studio --demo } finally { Pop-Location }
```

`--demo` 使用工程的遥测配置产生演示数据。
离线样例位于 `tests/data/project/`，需要编辑、生成或运行实验时，先复制到 `.temp/`。

使用 `ega sync [version]` 将 Forge 官方稳定版本合并到当前分支；省略版本时选择最新稳定版本。
该命令优先使用 `upstream`，其次使用 `origin`，要求工作区干净，并在合并前保存备份。
合并完成后安装对应版本的 CLI。

```powershell
./build/bin/ega.exe --root $forge sync
./build/bin/ega.exe --root $forge sync v0.4.1
./build/bin/ega.exe --root $forge sync --continue  # 解决冲突并暂存后完成合并
./build/bin/ega.exe --root $forge sync --abort     # 放弃合并并恢复原状态
```

## 测试与检查

测试代码集中存放于 `tests/<模块>/`，保留原有包内测试和私有函数断言。
在设置好上面的临时目录后，用 Go overlay 将测试挂接到相应源码包：

```powershell
$replace = @{}
$testFiles = @(Get-ChildItem tests -Recurse -File -Filter '*_test.go')
if ($testFiles.Count -eq 0) { throw '未找到测试文件' }
foreach ($file in $testFiles) {
    $module = $file.Directory.Name
    if ($module -eq 'cli') {
        $package = [regex]::Match([IO.File]::ReadAllText($file.FullName), '(?m)^package\s+(\w+)\b').Groups[1].Value
        $source = switch ($package) {
            'main' { 'src/cli' }
            'commands' { 'src/cli/commands' }
            'utils' { 'src/cli/utils' }
            default { throw "未知 CLI 测试包：$package" }
        }
    } else {
        $source = if ($module -eq 'studio') { 'src/studio' } else { "src/core/$module" }
    }
    $sourceDir = Join-Path $repo $source
    if (!(Test-Path $sourceDir -PathType Container)) { throw "未知源码目录：$source" }
    $virtual = Join-Path $sourceDir $file.Name
    if ((Test-Path $virtual) -or $replace.ContainsKey($virtual)) { throw "测试路径冲突：$virtual" }
    $replace[$virtual] = $file.FullName
    $replace[$file.FullName] = ''
}
@{ Replace = $replace } | ConvertTo-Json -Depth 4 | Set-Content -Encoding utf8NoBOM .temp/test-overlay.json
```

新增或移动测试后重新生成 overlay，然后运行：

```powershell
go mod verify
go vet "-overlay=.temp/test-overlay.json" ./src/...
go test "-overlay=.temp/test-overlay.json" ./src/...

# 单独运行 CLI、指定用例或生成覆盖率。
go test "-overlay=.temp/test-overlay.json" ./src/cli/...
go test "-overlay=.temp/test-overlay.json" -run '^TestGeneratedFilesMatchGolden$' ./src/core/config
go test "-overlay=.temp/test-overlay.json" "-coverprofile=.temp/coverage.out" ./src/...
```

测试工作目录为相应的 `src` 包目录，`t.TempDir()` 的文件位于 `.temp/tmp/`。
CLI 测试继续平铺在 `tests/cli/`，根据 `main`、`commands`、`utils` 包声明映射。
样例、golden 的来源及更新方法见 [tests/data/README.md](tests/data/README.md)。
常规测试使用仓库内的只读样例，无需相邻固件仓库或硬件；真实 Release 下载测试由
`EGA_RELEASE_LIVE_TEST=1` 单独启用。

已有基准二进制时，可以独立运行 CLI 行为对照：

```powershell
./tests/cli/compare.ps1 -Baseline .temp/baseline/ega.exe -Candidate build/bin/ega.exe
```

对照脚本自行设置子进程临时目录，比较退出码、stdout、stderr 和工程文件内容，
工作副本与报告均位于 `.temp/compare/`。

`.github/workflows/check.yml` 直接执行依赖检查、overlay 测试、前端和 Windows 应用构建，
并交叉编译 Linux amd64 CLI。

## 发布与版本

CLI 版本通过构建参数注入：

```powershell
go build -trimpath -ldflags "-s -w -X main.Version=0.4.1" -o build/bin/ega.exe ./src/cli
```

普通源码构建保留开发版本号；`tests/data/project/VERSION` 记录测试样例来源。
CLI 构建及 Release 资产统一命名为 Windows 的 `ega.exe`、Linux 的 `ega`，
与固件 setup 脚本和更新服务保持一致。桌面资产仍为 `ega-studio.exe`。
Release 标签继续与固件 `VERSION` 对齐。

正式发布由固件仓库的 `_tools/release.ps1` / `_tools/release.bash` 维护；更新子模块时，
需同步调整其中的源码路径和构建入口。

## 许可

本仓库以 [Apache License 2.0](LICENSE) 发布。`tests/data/project/` 中的配置、schema、
状态机示例与入口模板用于测试；完整机器人固件及内部依赖仍在固件仓库中维护。
