# EGA Forge Studio

EGA Forge 上位机源码与二进制发布仓库，包含命令行工具 **ega** 和 Windows 桌面端
**ega-studio**（Go + Wails v2 + Vue 3）。CLI 提供配置校验与生成、串口调试、变量读写、
Bench 数据采集与分析、固件构建及更新；桌面端提供日志、曲线、变量、连接、配置和状态机编辑。

固件仓库 `Fudan-RobotEGA/EGA-Forge` 通过 `_tools/studio` 子模块引用本仓库。
Studio 可以独立克隆、编译、安装与发版，操作机器人项目时再指定固件工程。

## 快速安装

### Windows（PowerShell 5.1 / PowerShell 7）

```powershell
irm https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.ps1 | iex
```

默认安装到 `%USERPROFILE%\.ega\cli\ega.exe`（自动加入用户 `Path`，全局可用 `ega`）与
`%USERPROFILE%\.ega\studio\ega-studio.exe`。支持环境变量：
`$env:EGA_VERSION = "v0.4.3"`、`$env:EGA_CLI_ONLY = "1"`、`$env:EGA_HOME`、`$env:EGA_NO_MODIFY_PATH = "1"`。

### Linux（bash）/ macOS Apple Silicon（zsh）

```bash
# Linux (bash)
curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | bash

# macOS (zsh)
curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | zsh
```

默认安装到 `~/.ega/cli/ega`，并自动写入 `~/.bashrc` 或 `~/.zshrc`。支持环境变量：
`EGA_VERSION=v0.4.3`、`EGA_HOME`、`EGA_NO_MODIFY_PATH=1`。

### 自我更新

安装后可在任意目录通过 `ega update` 自我更新：

```powershell
ega update              # 更新到最新正式版（若已安装 EGA Studio 桌面端会一并更新）
ega update --check      # 仅检查是否有新版本
ega update v0.4.3       # 切换到指定版本
ega update --cli-only   # 仅更新 CLI
ega update --studio     # 同时安装或更新 Windows 桌面端
```

`--studio` 可随时补装 Windows 桌面端；若因桌面端正在运行导致更新失败，关闭后重新运行 `ega update` 即可。

## 项目结构

```text
cmd/
  ega/                  CLI 可执行程序入口与版本注入
internal/
  cli/                  Cobra 根命令装配与执行
    commands/           子命令及其执行逻辑
    utils/              共用选项、连接、输出、进度、进程和 Release 辅助
  config/               配置加载、校验与代码生成
  protocol/             Debug 协议编解码
  transport/            串口传输
  session/              设备会话
  daq/                  数据采集
  bench/                实验执行与分析
studio/                 Wails 入口和桌面 Go 代码
  frontend/             Vue 前端及组件
testdata/               跨包共享的 project 样例、golden 基线和 config 校验样例
scripts/                安装脚本（install.*）、发布前自检脚本（preflight.*）与正式发版脚本（release.*）
build/                  构建资源和最终二进制
.temp/                  缓存、测试临时文件、前端输出和 Wails 打包工程（Git 忽略）
```

根目录保留一份 `go.mod`。单元测试以 `*_test.go` 命名，与被测源码同目录；
Go 工具链和 VSCode 可以直接识别各个包及其测试。
CLI 与桌面端共用 `internal/` 中的核心包，桌面端仍以 `main.App` 向前端提供 Wails 绑定。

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
go build -trimpath -o build/bin/ega.exe ./cmd/ega
```

### 前端

```powershell
npm --prefix studio/frontend ci
npm --prefix studio/frontend run build
```

Vite 将构建输出写入 `.temp/frontend/`，缓存写入 `.temp/vite-cache/`。
独立界面热更新使用 `npm --prefix studio/frontend run dev`；调用 Go 方法时需运行 Wails 宿主。

### Windows 桌面端

先完成前端构建，再在 `.temp/studio/` 组装 Wails 打包工程：

```powershell
$stage = Join-Path $repo '.temp/studio'
if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
New-Item -ItemType Directory -Force "$stage/frontend", "$stage/build" | Out-Null
Copy-Item go.mod, go.sum, studio/wails.json $stage
Get-ChildItem studio -File -Filter '*.go' |
    Where-Object { $_.Name -notlike '*_test.go' } |
    Copy-Item -Destination $stage
Copy-Item internal "$stage/internal" -Recurse -Exclude '*_test.go'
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
源码中的 `studio/frontend/dist/.gitkeep` 用于源码检出时的 embed 检查；
打包时嵌入上面构建的真实前端资源。

### Linux CLI

```bash
mkdir -p .temp/tmp .temp/go-cache build/bin
TMPDIR="$PWD/.temp/tmp" GOTMPDIR="$PWD/.temp/tmp" GOCACHE="$PWD/.temp/go-cache" \
  go build -trimpath -o build/bin/ega ./cmd/ega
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
离线样例位于 `testdata/project/`，需要编辑、生成或运行实验时，先复制到 `.temp/`。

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

设置好上面的临时目录后，直接使用 Go 原生命令：

```powershell
go mod verify
go vet ./...
go test ./...

# 单独运行 CLI、指定用例或生成覆盖率。
go test ./internal/cli/...
go test -run '^TestGeneratedFilesMatchGolden$' ./internal/config
go test "-coverprofile=.temp/coverage.out" ./...
```

单元测试与被测源码同目录，需要访问私有函数时使用相同包名；
公开 API 的黑盒测试可使用 `<包名>_test`。跨包或二进制级集成测试可按需创建 `tests/` 目录存放。
`t.TempDir()` 的文件位于 `.temp/tmp/`。

共享样例、golden 的来源及更新方法见 [testdata/README.md](testdata/README.md)。
包专属样例可放在对应包的 `testdata/`；Go 包扫描会跳过名为 `testdata` 的目录。
常规测试使用仓库内的只读样例，无需相邻固件仓库或硬件；真实 Release 下载测试由
`EGA_RELEASE_LIVE_TEST=1` 单独启用。

`.github/workflows/check.yml` 直接执行依赖检查、Go 测试、前端和 Windows 应用构建，
并交叉编译 Linux amd64 CLI。

## 发布与版本

本仓库通过根目录的 `VERSION` 与 `CHANGELOG.md` 独立管理版本与发布说明。
CLI 版本由 `cmd/ega/main.go` 传入命令层，通过构建参数注入：

```powershell
go build -trimpath -ldflags "-s -w -X main.Version=0.4.3" -o build/bin/ega.exe ./cmd/ega
```

普通源码构建保留开发版本号；`testdata/project/VERSION` 仅记录测试样例来源。
Release 资产统一携带平台与架构后缀并附带 SHA-256 校验清单：

- `ega-windows-amd64.exe`（Windows x64 CLI）
- `ega-linux-amd64`（Linux x64 CLI）
- `ega-darwin-arm64`（macOS Apple Silicon CLI）
- `ega-studio-windows-amd64.exe`（Windows x64 桌面端）
- `checksums.txt`（以上二进制资产的 SHA-256 校验清单）
- `install.ps1` / `install.sh`（Windows / Linux / macOS 一键安装脚本）

### 发布流程

1. 更新根目录 `VERSION`（`x.y.z`），并在 `CHANGELOG.md` 添加对应的 `## x.y.z` 条目，提交并合并到 `main`。
2. 运行发布前自检（包含 `go mod verify`、`gofmt`、`go vet`、`go test`、Windows/Linux/macOS CLI 交叉编译、前端与 Windows 桌面端构建及 `checksums.txt` 生成）：

```powershell
pwsh -NoProfile -File scripts/preflight.ps1
# 或在 Bash 环境：bash scripts/preflight.sh
```

3. 预演或正式发布到 `Fudan-RobotEGA/ega-forge-studio`（会校验 `main` 分支干净、打标签、推送并创建 GitHub Release、验证公开匿名下载）：

```powershell
pwsh -NoProfile -File scripts/release.ps1 -DryRun
pwsh -NoProfile -File scripts/release.ps1
# 或在 Bash 环境：bash scripts/release.sh [--dry-run]
```

> 桌面端（`ega-studio.exe`）依赖 Windows Wails 环境，正式全量发版需在 Windows 上执行。

## 许可

本仓库以 [Apache License 2.0](LICENSE) 发布。`testdata/project/` 中的配置、schema、
状态机示例与入口模板用于测试；完整机器人固件及内部依赖仍在固件仓库中维护。
