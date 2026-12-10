# AGENTS.md

本文件用于约束后续 AI Agent 在本仓库（`ega-forge-studio`）中的开发与维护行为。

该文件分为人工规则区和agent维护区。**人工规则区严禁agent修改**。

## 人工规则区







## 一、项目概览与目录结构

本项目是 EGA Forge 上位机源码仓库（Go module：`egaforge/studio`，Go 1.26+），同时包含命令行工具 **ega** 与桌面端 **ega-studio**（Wails v2 + Vue 3 + TypeScript + Vite）：

- `src/core/`：CLI 与桌面端共享核心逻辑（`bench`、`config`、`daq`、`protocol`、`session`、`transport`）。
- `src/cli/`：Cobra CLI 入口与命令（`main.go`、`root.go`、`commands/`、`utils/`），产物为 Windows `ega.exe` / Linux `ega`。
- `src/studio/`：Wails 桌面端 Go 代码（`main.App` 绑定与 `//go:embed all:frontend/dist`）及前端 `src/studio/frontend/`，产物为 `ega-studio.exe`。
- `tests/`：集中存放的全部 Go 测试（按模块分目录）、只读测试样例与 golden 基线（`tests/data/`）、CLI 对照脚本（`tests/cli/compare.ps1`）。
- `build/`：仅 `build/appicon.png` 与 `build/windows/*` 纳入 Git 跟踪；`build/bin/` 为本地构建输出（Git 忽略）。
- `.temp/`：所有本地临时文件、Go/npm/Vite 缓存、overlay 配置、前端构建输出（`.temp/frontend/`）、Wails 打包目录（`.temp/studio/`）和对照报告（Git 忽略）。

详细环境配置与完整发布流程见 `README.md` 与 `.github/workflows/check.yml`。

## 二、架构边界与跨端约束

1. **分层依赖**
   - 配置解析/校验/代码生成、串口传输、协议编解码、会话、采集与 Bench 分析等通用逻辑必须放在 `src/core/`。
   - `src/cli/` 与 `src/studio/` 只作为薄适配层调用 `src/core/`，**禁止 `cli` 与 `studio` 互相引用**。
2. **Studio 前后端绑定同步**
   - 前端**不引入** Wails 构建期生成的 `wailsjs` 模块，而是通过 `src/studio/frontend/src/api.ts` 封装 `window.go.main.App` 与 `window.runtime`。
   - 修改 `src/studio/*.go` 中暴露给前端的方法名、参数、返回值或 JSON 字段时，必须同步更新 `src/studio/frontend/src/api.ts` 及相关 TS 类型与组件。
3. **配置与设备表一致性**
   - 修改配置 schema、设备型号、状态机或生成器逻辑时，需同步检查 `src/core/config/`、前端配置模型/组件（`src/studio/frontend/src/`）与 `tests/data/` 的一致性。
4. **跨平台兼容性（Windows + Linux，兼顾后续 macOS）**
   - `src/core/` 与 `src/cli/` 必须始终保证 **Windows** 与 **Linux amd64（`CGO_ENABLED=0`）** 可正常编译，同时避免引入阻碍后续 **macOS（`darwin`）** 适配的写法。
   - 路径拼接统一使用 `path/filepath`，不硬编码 `\` 或盘符假设；OS 专属实现必须通过构建标签或文件后缀（`_windows.go`、`_unix.go` / `_linux.go` / `_darwin.go`）隔离。

## 三、测试结构与测试数据规则

1. **集中式测试 + Go Overlay（强制）**
   - 所有 Go 测试统一放在 `tests/<模块>/*_test.go`，**严禁在 `src/` 目录下直接创建 `*_test.go`**。
   - 映射规则：
     - `tests/cli/*_test.go` 按文件首行 `package` 映射：`main` → `src/cli`，`commands` → `src/cli/commands`，`utils` → `src/cli/utils`。
     - `tests/studio/*_test.go` → `src/studio`。
     - 其余 `tests/<模块>/*_test.go` → `src/core/<模块>`。
   - 新增、重命名或移动测试文件后，必须重新生成 `.temp/test-overlay.json`，再使用 `-overlay=.temp/test-overlay.json` 运行 `go vet` / `go test`。
2. **测试样例与 Golden 基线**
   - `tests/data/project/` 为只读测试快照，需要写入文件的测试必须先复制到 `t.TempDir()`。
   - `tests/data/golden/` 为逐字节生成器基线，仅在有意变更生成输出时使用 `EGA_GOLDEN_WRITE=1` 运行 `TestGeneratedFilesMatchGolden` 更新，并检查 `git diff -- tests/data/golden`。
   - 常规测试不得依赖真实硬件、外网或相邻固件仓库；联网 Release 测试仅由 `EGA_RELEASE_LIVE_TEST=1` 显式启用。

## 四、临时目录与工作区卫生

- 运行 Go / npm / Vite / Wails 命令前，将临时目录与缓存统一指向 `.temp/`，避免污染系统目录或仓库根目录。
- 保留 `src/studio/frontend/dist/.gitkeep`（源码检出时 `go:embed` 依赖该目录）；不要往跟踪目录写入构建产物、前端 `dist`、`wailsjs` 或 `.syso`。
- Wails 桌面端构建必须在 `.temp/studio/` 中 staging 后执行，再拷贝 `ega-studio.exe` 到 `build/bin/`（避免污染源码树）。
- 遵循 `.gitattributes`：除 `*.cmd` 为 CRLF 外，所有源码、配置、文档、脚本及 `tests/data/**` 统一使用 **LF** 换行符。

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

生成测试 overlay（使用 `.NET` 写无 BOM UTF-8，兼容 Windows PowerShell 5.1 与 PowerShell 7+）：

```powershell
$replace = @{}
foreach ($file in (Get-ChildItem tests -Recurse -File -Filter '*_test.go')) {
    $module = $file.Directory.Name
    if ($module -eq 'cli') {
        $pkg = [regex]::Match([IO.File]::ReadAllText($file.FullName), '(?m)^package\s+(\w+)\b').Groups[1].Value
        $source = switch ($pkg) { 'main' { 'src/cli' } 'commands' { 'src/cli/commands' } 'utils' { 'src/cli/utils' } default { throw "未知 CLI 测试包：$pkg" } }
    } else {
        $source = if ($module -eq 'studio') { 'src/studio' } else { "src/core/$module" }
    }
    $virtual = Join-Path (Join-Path $repo $source) $file.Name
    if ((Test-Path $virtual) -or $replace.ContainsKey($virtual)) { throw "测试路径冲突：$virtual" }
    $replace[$virtual] = $file.FullName
    $replace[$file.FullName] = ''
}
$json = @{ Replace = $replace } | ConvertTo-Json -Depth 4
[IO.File]::WriteAllText((Join-Path $repo '.temp/test-overlay.json'), $json, [Text.UTF8Encoding]::new($false))
```

### 按改动范围必跑项

| 改动范围 | 必跑验证 |
| --- | --- |
| `src/core/**`、`src/cli/**`、`tests/**` | 1. `gofmt -l` 检查改动 Go 文件<br>2. `go vet "-overlay=.temp/test-overlay.json" ./src/...`<br>3. `go test "-overlay=.temp/test-overlay.json"`（至少跑受影响包；跨模块改动跑 `./src/...`）<br>4. 编译校验：Windows CLI 与 Linux amd64 CLI（`GOOS=linux GOARCH=amd64 CGO_ENABLED=0`）均需编过；涉及 OS 适配代码时可追加 `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./src/cli` |
| `src/studio/frontend/**` | `npm --prefix src/studio/frontend run build`（包含 `vue-tsc --noEmit` 与 Vite 构建） |
| `src/studio/*.go`、`wails.json`、`build/windows/*` | 1. `gofmt -l` + overlay `go vet` + `go test "-overlay=.temp/test-overlay.json" ./src/studio`<br>2. 改动绑定/窗口/打包配置时，按 `README.md` 在 `.temp/studio/` 执行 `wails build` 验证打包 |
| `go.mod` / `go.sum` | 额外执行 `go mod verify` |

> 提示：若在 Windows PowerShell 5.1 中执行命令，避免使用 `&&` 链式语法，请用 `;` 并检查 `$LASTEXITCODE`。涉及 CLI 行为对照且存在基准二进制时，可按需运行 `./tests/cli/compare.ps1`。

## 六、语言风格与 Git 规范

- **语言**：文档、代码注释、CLI 帮助与提示、Studio UI 文案均以**中文**为主；代码标识符遵循 Go / TypeScript 常规命名。
- **CLI 文案原则**：操作说明、帮助描述和使用指引使用中文；专有名词、命令及参数名、配置键、数据类型、协议字段、状态标签和底层诊断信息保留原有英文。文案调整以清晰、自然和开发工具的使用习惯为准。
- **Git 操作**：允许 Agent 执行常规 Git 操作（查看状态、分支、暂存、提交等）。
- **Commit 规范**：保持英文 Conventional Commits 风格（如 `feat: ...`、`fix: ...`、`refactor: ...`、`docs: ...`、`test: ...`、`chore: ...`），单次提交聚焦单一主题。
- **提交前检查**：确认 `git status` 无 `.temp/`、构建产物、Wails 生成文件或无关改动被误纳入提交。
