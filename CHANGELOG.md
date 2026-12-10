# Changelog

本文件记录 EGA Forge Studio（`ega` CLI 与 `ega-studio` 桌面端）的独立发布变更。

## 0.4.3

- 采用标准 Go 项目布局（`cmd/ega/`、`internal/`、`studio/`、`testdata/`），支持仓库独立构建、测试与发版。
- CLI 帮助描述与提示文案中文化，并将 `update` 子命令重命名为 `sync`。
- 新增独立发布前自检脚本（`scripts/preflight.ps1` / `scripts/preflight.sh`）与正式发布脚本（`scripts/release.ps1` / `scripts/release.sh`）。
