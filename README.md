# EGA-Forge Studio

EGA-Forge 上位机工具集，包含跨平台命令行工具 **EGA-CLI**（`ega`）和 Windows 桌面端 **EGA-Studio**（`ega-studio`）。
CLI 提供基于 `egaproject.toml` 的配置校验与代码生成、串口调试、变量读写、Bench 数据采集与分析、固件构建及受管路径同步；
桌面端提供日志、实时曲线、变量、连接、配置和状态机编辑。

## 快速安装

### Windows（PowerShell 5.1 / PowerShell 7）

```powershell
irm https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.ps1 | iex
```

默认安装到 `%USERPROFILE%\.ega\cli\ega.exe`（自动加入用户 `Path`，全局可用 `ega`）与
`%USERPROFILE%\.ega\studio\ega-studio.exe`（需 Microsoft Edge WebView2 Runtime）。

常用环境变量：`$env:EGA_VERSION = "v0.5.0"`、`$env:EGA_CLI_ONLY = "1"`、`$env:EGA_HOME`、`$env:EGA_NO_MODIFY_PATH = "1"`。

### Linux（x64, bash）/ macOS（Apple Silicon, zsh）

```bash
# Linux (bash)
curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | bash

# macOS (zsh)
curl -fsSL https://github.com/Fudan-RobotEGA/ega-forge-studio/releases/latest/download/install.sh | zsh
```

默认安装到 `~/.ega/cli/ega`，并自动写入 `~/.bashrc` 或 `~/.zshrc`。

常用环境变量：`EGA_VERSION=v0.5.0`、`EGA_HOME`、`EGA_NO_MODIFY_PATH=1`。

## 自我更新

安装后可在任意目录通过 `ega update` 更新：

```powershell
ega update              # 更新到最新正式版（已安装桌面端时会一并更新）
ega update --check      # 仅检查是否有新版本
ega update v0.5.0       # 切换到指定版本
ega update --cli-only   # 仅更新 CLI
ega update --studio     # 安装或更新 Windows 桌面端
```

## 快速上手

在包含 `egaproject.toml` 的固件工程目录中直接运行 `ega`（也可用 `--root <路径>` 指定工程根目录）：

```powershell
ega version                         # 查看当前版本与平台
ega doctor                          # 检查本机开发与烧录环境
ega config check                    # 校验默认目标配置（[targets].default）
ega config generate --check         # 检查默认目标生成代码是否与配置同步
ega firmware build bench            # 按 egaproject.toml 声明构建 Bench 目标
ega --help                          # 查看全部子命令
```

同步固件仓库官方稳定版本的受管文件（依据 `egaproject.toml` 中的 `[sync]` 路径规则）：

```powershell
ega sync                            # 同步最新稳定版本到受管路径
ega sync v0.5.0                     # 同步指定版本
ega sync --force                    # 忽略受管路径本地未提交修改，强制覆盖
```

Windows 桌面端位于 `%USERPROFILE%\.ega\studio\ega-studio.exe`，在固件工程目录启动时会自动识别工程（可加 `--demo` 使用演示数据预览界面）。

## 从源码构建

前置依赖：Go 1.26+（构建桌面端另需 Node.js 24+ 与匹配的 Wails v2 CLI）。

```powershell
# 仅构建 CLI
go build -trimpath -o build/bin/ega ./cmd/ega

# 完整构建 CLI、前端与 Windows 桌面端
pwsh -NoProfile -File scripts/preflight.ps1
```

开发规范与维护流程见 [AGENTS.md](AGENTS.md)。

## 许可

本项目基于 [Apache License 2.0](LICENSE) 开源。
