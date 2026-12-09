# EGA Forge Studio

EGA Forge 上位机源码与二进制发布仓库，包含 Host CLI `ega` 和 Windows 桌面端
`ega-studio`（Go + Wails v2 + Vue 3）。CLI 提供配置校验与生成、串口调试、变量读写、
Bench 数据采集与分析、固件构建及更新；桌面端提供日志、曲线、变量、连接、配置和状态机编辑。

固件仓库 `Fudan-RobotEGA/EGA-Forge` 通过 `_tools/studio` 子模块引用本仓库。
Studio 可以独立克隆、编译和运行测试，操作真实机器人项目时再指定固件工程。

## 下载

Release 标签与对应固件的 `VERSION` 一致（如 `v0.4.1`）：

| 资产 | 用途 |
| --- | --- |
| `ega.exe` | Windows Host CLI |
| `ega` | Linux amd64 Host CLI |
| `ega-studio.exe` | Windows 桌面端 |

固件仓库的 `_tools/setup.ps1` / `_tools/setup.bash` 与 `ega update` 默认匿名下载
本仓库的 Release 资产。手工安装时，放到固件仓库根目录并保留原文件名。

## 开发环境

- Go 1.26+
- 桌面端开发：Node.js 24+、npm、与 `go.mod` 一致的 Wails v2 CLI
- Windows 桌面端运行：Microsoft Edge WebView2 Runtime
- 固件构建、烧录：另按固件仓库说明安装 CMake、Ninja、ARM GCC、OpenOCD

Windows 可用 Scoop 安装 Go；已有的 Node.js、Git 与 WebView2 可以继续使用：

```powershell
scoop install go

# 在本仓库根目录安装与 go.mod 匹配的 Wails CLI。
$wailsVersion = go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2
go install "github.com/wailsapp/wails/v2/cmd/wails@$wailsVersion"
wails version
wails doctor
```

Go 安装的命令默认位于 `$HOME\go\bin`，将该目录加入用户 PATH 后重新打开终端。

## 构建

以下命令从 Studio 仓库根目录执行。

### Windows CLI 与桌面端

```powershell
# 桌面端：Wails 按 wails.json 执行 npm ci 和 npm run build。
wails build -clean

# CLI 构建仅需 Go，也可以单独运行这一行。
go build -trimpath -o build/bin/ega.exe ./cmd/ega
```

产物为 `build/bin/ega.exe` 和 `build/bin/ega-studio.exe`。
`wails build -clean` 会清空 `build/bin/`，需要同时保留两个产物时，先构建桌面端再构建 CLI。

开发热更新：

```powershell
wails dev
```

### Linux CLI

```bash
go build -trimpath -o build/bin/ega ./cmd/ega
```

Linux 桌面端的系统依赖与打包流程另行验证，当前桌面端发布目标为 Windows amd64。

### 与固件工程配合

CLI 用 `--root` 指定固件根目录，也可在固件工程中运行，让它向上查找 `CMakeLists.txt`：

```powershell
$forge = (Resolve-Path ../EGA-forge).Path
./build/bin/ega.exe --root $forge --no-update-check config check robot
./build/bin/ega.exe --root $forge --no-update-check generated check --all

# GUI 从当前目录或可执行文件目录向上查找固件项目。
$studio = (Resolve-Path ./build/bin/ega-studio.exe).Path
Push-Location $forge
& $studio --demo
Pop-Location
```

`--demo` 使用该工程的遥测配置产生演示数据。离线试用样例可将当前目录切到
`testdata/project/`；编辑、生成等操作建议先将样例复制到临时目录。
`wails dev` 在 `_tools/studio` 子模块内运行时可直接发现上层固件工程。

## 测试与检查

Windows 上运行完整 Go 测试和前端生产构建：

```powershell
go mod verify
go vet ./...
go test ./...

npm --prefix frontend ci
npm --prefix frontend run build
```

`go test ./...` 使用仓库内的 `testdata/project/`，无需旁边的固件仓库或硬件。
`frontend/dist/.gitkeep` 使全新检出的源码满足 Go 的 embed 声明；
Vite 构建也会保留该占位文件。真正的桌面应用通过 `wails build` 打包前端。

YAML、schema、状态机样例与 golden 基线的来源、更新方法见
[testdata/README.md](testdata/README.md)。需要写盘的测试使用临时工程，常规测试保持样例不变。
真实 Release 下载测试由 `EGA_RELEASE_LIVE_TEST=1` 单独启用。

`.github/workflows/check.yml` 在 Windows 上执行独立检出测试、前端构建、CLI 与 GUI 构建，
并交叉编译 Linux amd64 CLI。

## 发布与版本

二进制通过 GitHub Releases 分发，源码、锁文件、构建资源和测试基线提交到 Git。
`.gitignore` 排除依赖、Wails 绑定和二进制，保留 `build/appicon.png` 与 `build/windows/`。
`.gitattributes` 固定测试数据与生成基线的行尾，保证跨平台逐字节比对。

正式发布仍由固件仓库的 `_tools/release.ps1` / `_tools/release.bash` 维护。
CLI 版本通过构建参数注入，例如：

```powershell
$version = (Get-Content "$forge/VERSION" -Raw).Trim()
go build -trimpath -ldflags "-s -w -X egaforge/studio/internal/cli.Version=$version" -o build/bin/ega.exe ./cmd/ega
```

普通源码构建保留 CLI 的开发版本号；`testdata/project/VERSION` 记录样例来源。
修改 Studio 后，先在本仓库提交并推送，再在固件仓库更新子模块指针。

原 TypeScript → Go/Wails 的迁移历史见 [MIGRATION.md](MIGRATION.md)。

## 许可

本仓库以 [Apache License 2.0](LICENSE) 发布。`testdata/project/` 中的配置、schema、
状态机示例与入口模板用于测试；完整机器人固件及其内部依赖仍在固件仓库中维护。
