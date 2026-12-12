# AGENTS.md

本文件用于约束后续 AI Agent 在本仓库（`ega-forge-studio`）中的开发与维护行为。

该文件分为人工规则区和agent维护区。**人工规则区严禁agent修改**。

## 人工规则区



## 以下为agent维护区

## 一、项目概览与目录结构

本项目是 EGA-Forge 上位机源码仓库（Go module：`egaforge/studio`，Go 1.26+），同时包含命令行工具 **EGA-CLI**（`ega`）与桌面端 **EGA-Studio**（`ega-studio`，Wails v2 + Vue 3 + TypeScript + Vite）：

- `cmd/ega/`：CLI 可执行程序入口，保留 `main.Version` 构建参数注入，定位为 Windows / Linux / macOS 三平台通用（产物为 `ega-windows-amd64.exe`、`ega-linux-amd64`、`ega-darwin-arm64`）。
- `internal/cli/`：Cobra 根命令装配与执行，`commands/` 存放子命令，`utils/` 存放共用辅助逻辑。
- `internal/{bench,config,daq,protocol,session,transport}/`：CLI 与桌面端共享核心逻辑。
- `studio/`：Wails 桌面端 Go 代码（`main.App` 绑定与 `//go:embed all:frontend/dist`）及前端 `studio/frontend/`，产物为 `ega-studio.exe`。
- `*_test.go`：单元测试与被测源码同目录；`testdata/config/` 保存配置错误校验基线。
- `references/EGA-Forge/`：跟踪 `EGA-Forge` 仓库 `main` 分支的 Git submodule，仅供开发查阅与手动验证参考（单元测试不得依赖）。
- `build/`：已跟踪的 `build/appicon.png` 与 `build/windows/*` 为打包资源，`build/bin/` 为最终构建输出；整个目录保持 Git 忽略规则。
- `.temp/`：本地临时文件、Go/npm/Vite 缓存、前端构建输出（`.temp/frontend/`）、Wails 打包目录（`.temp/studio/`）和对照报告（Git 忽略）。

详细环境配置与完整发布流程见 `README.md` 与 `.github/workflows/check.yml`。

## 二、架构边界与跨端约束

1. **分层依赖**
   - 配置解析/校验/代码生成、串口传输、协议编解码、会话、采集与 Bench 分析等通用逻辑放在 `internal/` 对应包中。
   - `cmd/ega/` 保持为薄入口；`internal/cli/` 与 `studio/` 调用共享核心包，**禁止 CLI 与 Studio 互相引用**。
2. **Studio 前后端绑定同步**
   - 前端通过 `studio/frontend/src/api.ts` 封装 `window.go.main.App` 与 `window.runtime`，保持现有绑定方式。
   - 修改 `studio/*.go` 中暴露给前端的方法名、参数、返回值或 JSON 字段时，必须同步更新 `studio/frontend/src/api.ts` 及相关 TS 类型与组件。
3. **配置、清单归属与设备表一致性**
   - `egaproject.toml` 归**业务工程（用户）所有**，是项目定位、`min_cli` 版本校验、`[targets]` + `variant` 配置/生成/构建以及 `[sync]` 同步边界的单一事实来源（Fail Fast；无 `egaproject.toml` 的 0.3.x / 0.4.x 旧工程由 `ega migrate` 迁移）。
   - **CLI 对 `egaproject.toml` 的读写边界**：绝大多数命令（`doctor`、`config`、`firmware`、`bench`、`debug`、`var`、`update` 等）对 `egaproject.toml` **严格只读**，按清单驱动 Forge 工程；仅在显式修改命令中做受限写入：`ega init` 在初始化或将模板仓库就地转为业务项目时原地更新 `[project]`（如 `name`、`type = "robot"`、`description`、`mcu`）与 `[forge]`（`version`、自定义 `upstream`）字段，`ega migrate` 为旧工程一次性生成初始清单，`ega sync` 仅在用户确认（或 `--yes`）后原地更新 `[forge].version`、上游抬高的 `[forge].min_cli` 及 `[sync].managed` 增量，**绝不覆盖**用户的 `[project]`、`[targets]`、`[sync].exclude` 与自定义注释；`manifest_version` 跨大版本变更禁止由 `ega sync` 自动修改，需拦截并引导升级 CLI / 运行 `ega migrate`。
   - 修改配置 schema、设备型号、状态机或生成器逻辑时，需同步检查 `internal/config/`、前端配置模型/组件（`studio/frontend/src/`）与 `testdata/config/` 的一致性。
4. **跨平台兼容性（Windows + Linux + macOS 三平台通用）**
   - `cmd/ega/` 与 `internal/` 必须始终保证 **Windows amd64**、**Linux amd64** 与 **macOS arm64**（均使用 `CGO_ENABLED=0`）三平台均可正常编译与运行。
   - 路径拼接统一使用 `path/filepath`，不硬编码 `\` 或盘符假设；OS 专属实现必须通过构建标签或文件后缀（`_windows.go`、`_unix.go` / `_linux.go` / `_darwin.go`）隔离。

## 三、测试结构与测试数据规则

1. **同目录单元测试**
   - Go 单元测试以 `*_test.go` 命名，与被测源码同目录，直接使用原生 `go test ./...` 与 `go vet ./...`。
   - 需要访问私有函数的测试使用被测包名；仅验证公开 API 的黑盒测试可使用 `<包名>_test`。
   - 跨包或完整程序的集成测试可按需集中放在 `tests/`；各目录遵循 Go 的包组织规则。
2. **测试样例与基线**
   - 跨包共享数据存放于根目录 `testdata/`（如 `testdata/config/` 错误校验基线）；包专属样例可放在包内的 `testdata/`。
   - 常规单元测试在 `t.TempDir()` 中自包含构造测试目录，不得依赖真实硬件、外网或 `references/` 子模块；联网 Release 测试仅由 `EGA_RELEASE_LIVE_TEST=1` 显式启用。

## 四、临时目录与工作区卫生

- 运行 Go / npm / Vite / Wails 命令前，将临时目录与缓存统一指向 `.temp/`，避免污染系统目录或仓库根目录。
- 保留 `studio/frontend/dist/.gitkeep`（源码检出时 `go:embed` 依赖该目录）；不要往跟踪目录写入构建产物、前端 `dist`、`wailsjs` 或 `.syso`。
- 修改完代码后，直接将最新编译产物输出到 `build/bin/` 并覆盖已有产物（如 `build/bin/ega-windows-amd64.exe`、`build/bin/ega-linux-amd64`、`build/bin/ega-darwin-arm64`、`build/bin/ega-studio-windows-amd64.exe`）作为标准行为，确保本地验证拿到最新二进制；`build/bin/` 已被 Git 忽略。
- Wails 桌面端构建必须在 `.temp/studio/` 中 staging 后执行，再拷贝 `ega-studio.exe`（或 `ega-studio-windows-amd64.exe`）到 `build/bin/`（避免污染源码树）。
- 遵循 `.gitattributes`：除 `*.cmd` 为 CRLF 外，所有源码、配置、文档、脚本及 `testdata/**` 统一使用 **LF** 换行符。

## 五、分层验证门禁（按改动范围执行，不必每次全量）

### 公共准备（PowerShell 5.1 与 7+ 均兼容）

```powershell
$repo = (Get-Location).Path
$tmp = Join-Path $repo '.temp/tmp'
foreach ($name in @('TEMP', 'TMP', 'TMPDIR', 'GOTMPDIR')) { Set-Item "Env:$name" $tmp }
$env:GOCACHE = Join-Path $repo '.temp/go-cache'
$env:npm_config_cache = Join-Path $repo '.temp/npm-cache'
New-Item -ItemType Directory -Force $tmp, $env:GOCACHE, $env:npm_config_cache, 'build/bin' | Out-Null
```

### 按改动范围必跑项

| 改动范围 | 必跑验证 |
| --- | --- |
| `cmd/**`、`internal/**`、`tests/**`、`testdata/**` | 1. `gofmt -l` 检查改动 Go 文件<br>2. `go vet ./...`<br>3. `go test`（至少跑受影响包；跨模块改动跑 `./...`）<br>4. 三平台编译校验：Windows amd64（`GOOS=windows GOARCH=amd64 CGO_ENABLED=0`）、Linux amd64（`GOOS=linux GOARCH=amd64 CGO_ENABLED=0`）与 macOS arm64（`GOOS=darwin GOARCH=arm64 CGO_ENABLED=0`）CLI 均需编过，并将对应产物直接输出覆盖到 `build/bin/`（`build/bin/ega-windows-amd64.exe`、`build/bin/ega-linux-amd64`、`build/bin/ega-darwin-arm64`） |
| `studio/frontend/**` | `npm --prefix studio/frontend run build`（包含 `vue-tsc --noEmit` 与 Vite 构建） |
| `studio/*.go`、`studio/wails.json`、`build/windows/*` | 1. `gofmt -l` + `go vet ./studio` + `go test ./studio`<br>2. 改动绑定/窗口/打包配置时，按 `README.md` 在 `.temp/studio/` 执行 `wails build` 验证打包 |
| `go.mod` / `go.sum` | 额外执行 `go mod verify` |

> 提示：若在 Windows PowerShell 5.1 中执行命令，避免使用 `&&` 链式语法，请用 `;` 并检查 `$LASTEXITCODE`。

## 六、语言风格与 Git 规范

- **语言**：文档、代码注释、CLI 帮助与提示、Studio UI 文案均以**中文**为主；代码标识符遵循 Go / TypeScript 常规命名。
- **CLI 与 UI 文案原则**：操作说明、帮助描述、提示语和使用指引使用自然流畅的中文；专有名词、命令及参数名、配置键、数据类型、协议字段、状态标签和底层诊断信息保留原有英文。
- **避免生硬直译与机械表达**：面向用户的 CLI 输出、Studio 界面和文档文案严禁使用直译腔或内部实现视角用语，例如不要使用「受管文件 / 受管路径 / 受管规则」「豁免路径 / 豁免文件」「待诊断目录」「点击行」「内置工具版本」等表述；对应场景统一使用「同步路径 / 同步文件 / 同步规则」「排除路径 / 排除文件」「目标目录」「点击展开」「当前 Studio 版本」等更符合中文开发工具习惯的自然表达。
- **Git 操作**：允许 Agent 执行常规 Git 操作（查看状态、分支、暂存、提交等）。
- **Commit 规范**：保持英文 Conventional Commits 风格（如 `feat: ...`、`fix: ...`、`refactor: ...`、`docs: ...`、`test: ...`、`chore: ...`），单次提交聚焦单一主题。
- **提交前检查**：确认 `git status` 无 `.temp/`、构建产物、Wails 生成文件或无关改动被误纳入提交。
