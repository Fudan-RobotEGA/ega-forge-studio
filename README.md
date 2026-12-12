# EGA-Forge Studio

EGA-Forge 上位机工具集，包含跨平台命令行工具 **EGA-CLI**（`ega`）和 Windows 桌面端 **EGA-Studio**（`ega-studio`）。
CLI 提供基于 `egaproject.toml` 的配置校验与代码生成、串口调试、变量读写、Bench 数据采集与分析、固件构建及框架文件同步；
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
ega doctor                          # 离线诊断开发环境、工程配置和代码一致性
ega config check                    # 校验默认目标配置（[targets].default）
ega config generate --check         # 检查默认目标生成代码是否与配置同步
ega firmware build bench            # 按 egaproject.toml 声明构建 Bench 目标
ega --help                          # 查看全部子命令
```

### 初始化本地项目

```powershell
ega init infantry-2026              # 在新目录或空目录中创建项目
ega init                            # 初始化当前空目录，或将当前 forge 模板转换为 robot
ega init hero --yes                 # 使用本地默认值
ega init hero --upstream ../EGA-Forge --version v0.5.0  # 从带稳定版本标签的本地 Git 仓库离线创建
```

新建项目时，`ega init` 默认下载官方最新稳定模板（要求 v0.5.0 或更高版本），生成默认目标代码并初始化本地 Git。用 `--no-generate` 或 `--no-git` 可跳过相应步骤。默认不检查 GitHub 登录状态、不提交代码、不修改远端，也不发布项目。

- 空目录可以仅含有效的 `.git/`，此时仓库须无提交历史、无暂存文件。其他普通非空目录、用户主目录、桌面、文档、下载、临时目录本身及已有工程的子目录会被拒绝。请在合适的位置指定新项目目录。
- 已有项目需具备合法的 `egaproject.toml`、关键框架目录、CMake 文件及默认目标配置。转换 `forge` 时保留源码和 Git 历史；覆盖或清理已有生成文件前会列出路径并单独确认。对 `robot` 重复执行会直接显示项目信息。旧版工程请使用 `ega migrate`。

### 可选：发布到 GitHub 私有仓库

```powershell
ega init infantry-2026 --publish    # 本地初始化完成后进入发布流程
ega init --publish                  # 从已有业务项目发布
ega init --publish --owner my-team  # 指定目标组织或当前登录的个人账号
```

发布需要交互式终端。第一次确认后才检查 GitHub 登录和仓库归属；核对目标、分支、历史及待提交内容后，再次确认才会提交、创建空的私有仓库并推送。两次确认按回车均取消发布，`--yes` 只适用于本地初始化。取消或发布失败时保留本地项目。

新建时仅提交本次初始化产生的项目文件。已有 `robot` 项目会发布当前分支历史及已暂存的变更，请先用 `git status` 核对范围。没有提交历史的现有项目请先用 `git add <路径>` 选择要发布的文件（包括 `egaproject.toml`）。原模板 `origin` 经确认后保留为 `upstream`，已有其他 `origin` 时停止发布。

### 同步与迁移

同步固件仓库官方稳定版本的框架文件（依据 `egaproject.toml` 中的 `[sync]` 路径规则）：

```powershell
ega sync                            # 同步最新稳定版本到清单指定的同步路径
ega sync v0.5.0                     # 同步指定版本
ega sync --force                    # 忽略同步路径下的本地未提交修改，强制覆盖
ega migrate --dry-run               # 预览旧版工程（0.3.x / 0.4.x）迁移方案
ega migrate                         # 迁移旧版工程到 egaproject.toml 结构并自动诊断验证
```

## Windows 桌面端

在 Windows 上运行 `ega studio` 即可启动桌面端。Studio 使用当前终端所在目录作为工作目录，启动后终端可继续使用。CLI 优先启动与自身放在同一目录的 Studio，其次查找 `$EGA_HOME/studio/ega-studio.exe`（默认在用户目录的 `.ega` 下）。尚未安装时运行 `ega update --studio`。

```powershell
ega studio                     # 从工程目录或其子目录启动
ega studio --demo              # 启用演示数据
ega studio --root .\Hero       # 指定要打开的工程
```

Studio 优先使用 `--root`，其次使用 `EGA_ROOT`。两者都未指定时，依次从工作目录和程序所在目录向上查找清单。显式路径或清单有误时，窗口会显示错误，可重新打开工程。可选参数 `--demo` 在启动时为默认 Competition 目标启用演示数据。

- 编辑目标初始取 `[targets].default`。切换编辑目标保留当前调试连接。切换调试目标会断开连接并清空运行数据。
- Competition 支持调试和状态机。Bench 支持设备和 DAQ 配置。默认目标为 Bench 时，可另选 Competition 目标进行调试。
- 保存只生成当前目标。多个目标共用生成目录或生成会删除残留文件时，请先核对确认框中的影响范围。修改共享状态机后，其他引用它的目标需要单独重新生成。

## 工程诊断

### Studio

点击左侧底部的「诊断」、状态栏工程名或按 `Ctrl+7` 打开诊断页。未加载工程时可检查本机开发环境；打开新工程失败时可单独诊断失败目录，原工程的连接和草稿保持不变。

- **本地诊断**：基于磁盘文件检查开发环境与全部目标的配置、生成文件及同步设置，支持按目标筛选或仅看异常，并可直接跳转至对应目标的配置页或状态机页处理。
- **版本检查**：分别比对当前 Studio、PATH 中的 `ega` 以及工程清单中的 EGA-Forge 版本（Forge 仅对无凭据的 HTTPS 上游自动查询）。展开对应条目可查看路径与更新命令。
- **缓存与只读**：打开工程时后台自动检查更新（成功缓存 24 小时，失败后 6 小时重试，离线保留上次结果）；设置 `EGA_NO_UPDATE_CHECK=1` 可关闭自动联网，手动点击「检查更新」会忽略缓存。诊断页本身只读工程，不直接修改文件。

### CLI

```powershell
ega doctor                           # 检查开发环境和工程，核对默认目标的配置与代码
ega doctor --target bench            # 改为核对 bench 目标的配置与代码
ega doctor --verbose                 # 展开工具路径、生成文件、CubeMX 配置和战队同步范围
ega doctor --project-only --all-targets --strict --format json  # CI：仅检查工程
ega doctor --env-only                # 仅检查工具链与 PATH 中的 ega
```

工程根目录优先取 `--root`，其次取 `EGA_ROOT`，默认从当前目录向上查找 `egaproject.toml`。
同时含 `_egadapter/`、`_cmake/` 和 `CMakeLists.txt` 的工程即使丢失清单也会报告错误。
普通目录默认只检查环境；显式指定根目录、`--project-only`、`--target` 或 `--all-targets` 时要求找到工程。

- 工程检查包括清单和 CLI 版本、工程结构、所有目标的配置路径与生成目录、CMake 配置/构建预设，以及战队统一管理和同步时排除的文件与文件夹。
- “配置与代码检查目标”列出本次核对 YAML、生成文件、状态机声明与更新调用、CubeMX 生成代码的构建目标。默认取 `[targets].default`；用 `--target` 指定一个目标，或用 `--all-targets` 检查全部目标。
- CubeMX 检查只核对目标 YAML 的 `overrides` 中声明的设置，用于发现重新生成代码后被重置的值。正常时只显示数量，异常或使用 `--verbose` 时显示具体设置。
- 文本报告按组列出检查结果，默认汇总正常项、展开异常详情。`--verbose` 仅展开文本明细，统计和退出码仍按原始检查项计算，JSON 输出保持一致。
- 诊断只读取本地工程，跳过自动更新检查，不构建、生成或同步文件。生成目录有风险时，请先检查 `generated_dir`；`ega config generate` 会清理目录中的残留文件。
- Bench 按需生成。Studio 和 `ega doctor` 在 Bench 生成目录缺失或为空时跳过代码一致性检查，已有产物时仍检查缺失、变更及残留文件。显式运行 `ega config generate bench --check` 仍要求生成文件完整。
- `OK` 表示通过，`WARN` 提示需确认的差异（如竞赛目标尚未生成的文件），`ERROR` 指明错误，`SKIP` 标记前置条件缺失或不适用的检查。默认完成诊断后返回 0；加 `--strict` 时有 `ERROR` 返回 1。参数错误始终返回非零。
- `--format json` 保留工具链顶层字段，增加 `cli`、`project.checks` 和 `summary`（`errors`、`warnings`、`skipped`）。未执行的环境或工程部分省略；严格模式失败时仍先向标准输出写完整报告。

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
