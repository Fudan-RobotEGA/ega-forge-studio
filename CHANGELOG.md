# Changelog

本文件记录 EGA-Forge Studio（`EGA-CLI` 与 `EGA-Studio`）的独立发布变更。

## 0.6.3

- 新增 `ega migrate` 旧版工程（0.3.x / 0.4.x）迁移与验证命令：支持 `--dry-run` 预览、`--to` 指定目标版本、`--yes`、`--force`、`--no-backup` 与 `--build` 编译验证；自动识别旧版工程并生成 `egaproject.toml`（将旧 `config/targets/test.yaml` 自动对齐重命名为 `bench.yaml`）、清理旧框架残留、同步新版框架文件、精确改写业务源码行首 `#include "_ega/..."`、创建本地 Git 回滚标签 `pre-migrate-*`，并在迁移后自动运行 `ega doctor` 验证。
- 增强旧版工程识别与诊断：在旧工程中执行常规命令或 `ega doctor` 时自动检测旧版结构并引导迁移；`ega doctor` 新增 `app/robot.hpp` 的 `v0.3.1+` 安全接口缺失检测，并优化构建目标摘要去重显示。
- 增强 `ega sync` 上游清单同步能力：同步前自动读取目标版本的 `egaproject.toml`，拦截不兼容的 `manifest_version` 大版本升级（引导运行 `ega migrate`）与过旧的 CLI 版本（引导运行 `ega update`），并在用户确认（或 `--yes`）后原地更新 `[forge].version`、上游抬高的 `[forge].min_cli` 及 `[sync].managed` 增量，保留用户的 `[project]`、`[targets]`、`[sync].exclude` 与自定义注释。

## 0.6.2

- 升级自动版本检测为**零阻塞后台刷新架构**：统一缓存至 `~/.ega/update-check.json`（成功缓存 24 小时、断网/超时失败冷却 6 小时、后台拉起 1 分钟防并发冷却），前台命令结束时仅读本地缓存即刻输出提示，缓存过期时通过脱离终端的后台进程静默刷新，避免赛场或离线环境下阻塞前台命令。
- 新增 **EGA-CLI 自身更新提示**，并与 **EGA-Forge 工程更新提示**统一收口：检测到新版本时在交互终端向 `stderr` 提示运行 `ega update` 或 `ega sync`（含备份提醒）；开发版 CLI、模板源仓、`doctor`/`version`/`update`/`sync` 等命令及非 TTY 场景自动静默。
- 执行 `ega update` 与 `ega sync` 时顺手刷新本地版本缓存，避免更新后残留旧提示。

## 0.6.1

- 全面升级 `ega doctor` 为离线只读工程诊断：支持同时或分别检查本机开发环境（含 PATH 中的 `ega` 可用性与版本一致性）与 Forge 工程（`egaproject.toml` 清单与 `min_cli` 版本门禁、工程目录与脚手架、全部构建目标与 `CMakePresets.json` 预设/工具链、YAML 配置与生成文件一致性、状态机接线、CubeMX `overrides` 漂移、战队文件同步规则）；新增 `--verbose`、`--env-only`、`--project-only`、`--all-targets`，完善 `--strict` 与 `--format json` 报告输出。
- 抽取 `internal/cmake` 与 `internal/syncrules` 公共包，统一固件构建、文件同步与离线诊断的预设解析及路径规则校验。
- 重构竞赛应用脚手架模板为内置嵌入文件，并为 `app/main.cpp` 提供兜底补齐。
- 清理 `internal/` 中未使用的冗余代码，完善跨平台测试覆盖。

## 0.6.0

- 新增 `egaproject.toml` 项目总清单解析与校验：以 `egaproject.toml` 作为项目根目录识别与单一事实来源，接入 `manifest_version` 与 `[forge].min_cli` SemVer 版本门禁（不再兼容无 `egaproject.toml` 的旧工程）。
- 全链路切换为 `[targets]` + `variant` 声明式驱动：`config`、`firmware`、`bench` 等命令均从 `egaproject.toml` 读取目标配置、生成目录、`variant`（`competition` / `bench`）及 CMake 预设，并在调用 `cmake --preset` 时显式透传 `-DEGA_CONFIG_TARGET` 与 `-DEGA_FIRMWARE_VARIANT`。
- 适配 Bench 目录重构：标准实验场景默认目录迁至 `_bench/scenarios/`；将 `ega generated check` 合并为 `ega config generate --check`（移除顶层 `ega generated` 以及多目标共享目录易冲突的 `--all` 参数，按目标逐个生成与校验）。
- 重写 `ega sync` 为基于 `[sync].managed` / `[sync].exclude` 的类 `.gitignore` 路径规则同步（锚定项目根目录，支持 `dir/`、单文件、`*`、`?`、`**`）：增加 `type = "forge"` 模板仓保护、受管路径脏改动拦截、`--force` 强制覆盖、路径越界与符号链接防逃逸保护、未变更文件跳过写入优化，并在同步完成后原地更新 `[forge].version`；后台更新提示同步改读 `[forge].version` 与 `[forge].upstream`。
- 移除独立快照 `testdata/project/` 及依赖它的旧测试，新增 `references/EGA-Forge` submodule 供后续开发参考。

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
