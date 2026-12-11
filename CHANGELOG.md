# Changelog

本文件记录 EGA Forge Studio（`ega` CLI 与 `ega-studio` 桌面端）的独立发布变更。

## 0.5.2

- 规范 `--root` 与项目根目录解析：统一收口到 `utils.ProjectRoot`（支持 `EGA_ROOT` 环境变量回退），将相对路径转为绝对路径并校验目录有效性，修复相对路径 `--root` 下构建与烧录路径双重拼接的问题；改进自动向上查找逻辑，要求同时具备 `CMakeLists.txt` 与 `config/targets`，避免在含子 `CMakeLists.txt` 的目录中误判。
- 补齐 `ega bench report` 对 `--root` 与 `bench/runs/<运行名>` 的支持，同时保留直接指定本地实验目录的离线使用方式。
- 改进 `ega firmware`（`build` / `flash` / `deploy`）：提前解析 `CMakePresets.json`（及可选 `CMakeUserPresets.json`）校验预设并计算真实 `binaryDir`；为 `flash` / `deploy` 新增 `--file` 参数以支持指定固件烧录；未找到默认产物 `bin/EGAForge` 时列出可烧录候选（`.elf` / `.hex` 或无后缀 ELF）并引导使用 `--file`。
- 优化 Windows `ega update` 自我更新体验，静默处理当前进程占用的 `.old` 备份文件。

## 0.5.1

- 升级 `ega doctor`：支持脱离固件工程目录独立运行，完整检查构建必需工具（`cmake >= 3.22.0`、`ninja`、`arm-none-eabi-gcc/g++/objcopy/size`）与可选工具（`openocd`、`git`），按平台输出可直接执行的安装命令，并支持 `--format json` 与 `--strict`。
- 为 `ega firmware`（`build` / `flash` / `deploy`）与 `ega sync` 增加前置工具链预检，缺失或版本过低时快速失败并引导运行 `ega doctor`。
- 优化跨平台安装脚本（`scripts/install.ps1` / `scripts/install.sh`）：修复 PowerShell `irm | iex` 与 zsh 兼容性，优先通过重定向解析最新版本并统一 ASCII 英文输出，安装完成后自动进行非阻塞工具链检查与提示。

## 0.5.0

- 采用标准 Go 项目布局（`cmd/ega/`、`internal/`、`studio/`、`testdata/`），支持仓库独立构建、测试与发版。
- CLI 帮助描述与提示文案中文化，并将 `update` 子命令重命名为 `sync`。
- 新增独立发布前自检脚本（`scripts/preflight.ps1` / `scripts/preflight.sh`）与正式发布脚本（`scripts/release.ps1` / `scripts/release.sh`）。
- 发布资产统一带平台架构后缀（`ega-windows-amd64.exe`、`ega-linux-amd64`、`ega-darwin-arm64`、`ega-studio-windows-amd64.exe`）并附带 `checksums.txt`；`ega version` 输出增加运行平台与架构信息。
- 新增跨平台一键安装脚本（`scripts/install.ps1` 支持 PowerShell 5.1/7，`scripts/install.sh` 支持 Linux bash / macOS zsh），安装至 `~/.ega/cli` 与 `~/.ega/studio` 并自动配置全局 `PATH`。
- 新增 `ega update` 自我更新命令（支持 `--check`、`--cli-only`、`--studio`、`--force` 及指定版本），通过 `checksums.txt` SHA-256 与冒烟校验后原子替换本地二进制。
- `ega sync` 与上位机二进制更新解耦，仅负责同步固件工程代码。
