# Changelog

本文件记录 EGA Forge Studio（`ega` CLI 与 `ega-studio` 桌面端）的独立发布变更。

## 0.5.0

- 采用标准 Go 项目布局（`cmd/ega/`、`internal/`、`studio/`、`testdata/`），支持仓库独立构建、测试与发版。
- CLI 帮助描述与提示文案中文化，并将 `update` 子命令重命名为 `sync`。
- 新增独立发布前自检脚本（`scripts/preflight.ps1` / `scripts/preflight.sh`）与正式发布脚本（`scripts/release.ps1` / `scripts/release.sh`）。
- 发布资产统一带平台架构后缀（`ega-windows-amd64.exe`、`ega-linux-amd64`、`ega-darwin-arm64`、`ega-studio-windows-amd64.exe`）并附带 `checksums.txt`；`ega version` 输出增加运行平台与架构信息。
- 新增跨平台一键安装脚本（`scripts/install.ps1` 支持 PowerShell 5.1/7，`scripts/install.sh` 支持 Linux bash / macOS zsh），安装至 `~/.ega/cli` 与 `~/.ega/studio` 并自动配置全局 `PATH`。
- 新增 `ega update` 自我更新命令（支持 `--check`、`--cli-only`、`--studio`、`--force` 及指定版本），通过 `checksums.txt` SHA-256 与冒烟校验后原子替换本地二进制。
- `ega sync` 与上位机二进制更新解耦，仅负责同步固件工程代码。
