# 上位机迁移记录

> **历史记录**：下文保留原 EGA-Forge 仓库中的迁移决策与路径。
> Studio 现已独立到 `Fudan-RobotEGA/ega-forge-studio`，由固件仓库通过
> `_tools/studio` 子模块引用。当前构建与测试步骤见 [README.md](README.md)，
> 独立测试样例与来源见 [testdata/README.md](testdata/README.md)。
> 原目录下的发布脚本继续由固件仓库维护，本文中的旧目录布局与 CI 决策供历史查阅。

本文件记录 `_tools/host`（Node.js + TypeScript）到 `_tools/studio`（Go + Wails）的迁移进度、
验证方式、已知问题与踩坑结论。`_tools/host` 已在 B4 中删除，本章程完成后再并入
`_tools/studio/README.md`。

- 分支：`feat/host-go`
- 最后更新：2026-10-29
- 代码规模：Go 约 9.4k 行（含测试），前端约 4.1k 行

---

## 1. 已定决策

| 决策 | 结论 | 说明 |
| --- | --- | --- |
| 语言 / 框架 | **Go 1.26 + Wails v2.17** | 单个可执行文件，运行时只依赖 Windows 自带的 WebView2 |
| 图表 | **uPlot** | 缩放/游标/多轴性能优于 ECharts；ECharts 游标延迟约为 uPlot 的 9 倍 |
| 分发 | **组合①：源码入库，二进制走 Release** | 仓库只放源码；`_tools/bin/` 由 launcher 按 `VERSION` 安装，不入 git 历史 |
| 更新 | 保留 `git merge` 语义 | 用户改过的框架文件靠三方合并保护 |
| 仓库 | 单仓库，工具源码在 `_tools/studio/` | 工具与配置 schema 一起演进，避免跨仓对齐 |
| 版本 | 根 `VERSION` 唯一真相 | 工具版本 == 仓库版本；Go 版由构建期 `ldflags` 注入 |
| `debug shell` | **不移植** | 能力被 GUI「日志 + 变量」覆盖 |
| 回放 | **不做** | 只做数据导出（JSONL / CSV） |
| 绘图协议 | telemetry + FireWater | 与旧版保持一致 |

---

## 2. 当前进度

| 模块 | 状态 | 验证方式 |
| --- | --- | --- |
| `internal/protocol` | ✅ 完成 | 与 TS 版逐字节向量比对（分片、坏 CRC、前导脏字节） |
| `internal/transport` | ✅ 完成 | 端口排序单测；真实设备联调待做 |
| `internal/config` | ✅ 完成 | **golden 12 个生成文件逐字节一致**（`EGA_GOLDEN_WRITE=1` 可重建）；39 条校验文案回归基线 |
| `internal/session` | ✅ 基本完成 | 供 GUI 使用；变量读写等待器 5s 超时 |
| CLI：config / generated / var / debug send / test / firmware / doctor | ✅ 完成 | 输出与 TS 版逐行比对（`var list`、`test list`、`config check`） |
| CLI：`ega update` | ✅ 完成 | `internal/cli/update_test.go` 用临时 git 仓库跑真实合并（快进/多标签/指定标签/脏工作区/已最新/非法标签/冲突/continue/abort/检查缓存）；真实仓库手动冒烟 |
| GUI：日志 / 曲线 / 变量 / 连接四页 | ✅ 可用 | 演示模式无硬件验证 |
| GUI：原始字节通道（任意 Debug 消息按字节拆曲线、多消息同屏） | ✅ 完成 | 假后端 + headless Edge 实测：0x71/0x72 两条消息的字节同屏、关开关后通道与选中项一起收敛 |
| GUI：数据导出 | ✅ 完成 | 日志 JSONL、曲线 CSV |
| GUI：配置页（主机 / 设备 / 变量 / Debug / 测试 / 覆盖项 + 预览 diff） | ✅ 完成 | 假后端 + headless Edge 实测：树、增删设备、协议字段表、dirty 收敛、预览 diff、保存重生成、revision 冲突「覆盖保存」、脏切换拦截、`Ctrl+S`；`internal/config/document_test.go` 7 例（往返逐字节一致）+ `configeditor_test.go` 7 例（预览不写盘、非法编辑、冲突、保存后重生成） |
| launcher（`ega` / `ega.cmd`） | ✅ 完成 | Windows 与 sh 两条路径都实测：缺二进制自动构建、版本不符重建、参数透传、无 Go 时报错 |
| 发布版本 | ✅ 脚本化 | 构建全部在本地：改 `VERSION` 与 `CHANGELOG.md` → 跑 `pwsh _tools/release.ps1`（或 `bash _tools/release.bash`），它校验工作区与标签、跑 preflight、打标签推送，并把 `ega.exe`/`ega`/`ega-studio.exe` 同时发到公开分发包与私有源仓库，最后验证匿名下载；步骤见 `README.md` 的「发布版本」。曾写过一个 tag 触发的 `.github/workflows/release.yml`，因「就一个人发版、本地构建更省事」而撤掉；`check.yml` 与 `fetch --bundle` 离线包均已放弃 |

关键提交：`ce5ac1d` 基线 → `69b929f` 协议 → `e0918dc` 配置校验 → `abbf916` 生成器 →
`9923a8f` 变量 → `bd39300` 固件/测试 → `e6dc9d5` GUI 首版 → `b4b422d` 拖动平移 →
`82636f0` FireWater 绘图 → `2ce2a49` 多协议混流 → `3ab0284` 连线方式 → `bd3507a` 阶梯数据层 →
`c8b258e` 点数诊断 → `050ece8` 点数修复 → `fd33e41` 迁移文档 → `7ab1b5d` 三条 GUI 缺陷 →
`9eea024` `ega update` → `970cd9e` launcher 切换 → `290d0c1` 删除 `_tools/host` →
`e095994` 窗口尺寸记忆 / 图标 / 快捷键 → `8c8da3c` 原始字节通道 →
`6169b09` 配置页。

---

## 3. 验收与验证手段

迁移的正确性不靠"看起来一样"，而是逐字节比对：

| 手段 | 位置 | 说明 |
| --- | --- | --- |
| golden 基线 | `_tools/studio/testdata/golden/` | 12 个生成文件；`TestGeneratedFilesMatchGolden` 逐字节比对 |
| 写盘一致性 | `TestGenerateWritesGoldenContents` | 临时目录生成后与基线比对 |
| YAML 往返 | `TestDocumentRoundTripIsByteExact` | 未编辑的 `robot.yaml` / `test.yaml` 经 `Document.Text()` 后**逐字节**相同（含 CRLF、空行、注释、`0x` 写法） |
| 配置页流水线 | `configeditor_test.go` | 预览不写盘、非法编辑不写盘、stale revision 返回 `conflict`、保存后重新生成 |
| 协议向量 | `internal/protocol/protocol_test.go` | 由 TS 版生成的完整帧十六进制 |
| 校验文案 | `internal/config/testdata/broken.errors.txt` | 39 条错误，顺序与文案都要一致 |
| CLI 输出 | 手工比对 | `var list`、`var check`、`test list`、`config check` 与 TS 版逐行相同 |

回归命令：

```bash
cd _tools/studio
go vet ./... && go test ./...
```

---

## 4. 目录结构

```
_tools/studio/
├ main.go              Wails 入口（//go:embed all:frontend/dist）
├ app.go               绑定给前端的方法 + 原生菜单已移除 + 演示模式
├ configeditor.go      配置页绑定：文档快照 / 预览 / 保存 + 重新生成
├ wails.json
├ cmd/ega/main.go      CLI 入口
├ internal/
│  ├ protocol/         帧编解码、CRC16、流式切帧、VarTable
│  ├ transport/        串口收发、帧投递、诊断统计
│  ├ config/           保序 YAML、加载、校验、渲染、生成、脚手架、覆盖项、节点补丁（document.go）
│  ├ session/          Debug 会话（连接、事件分发、变量读写、遥测解码）
│  └ cli/              子命令
├ frontend/
│  ├ src/studio.ts     共享状态、事件处理、FireWater 解析、导出
│  ├ src/chartView.ts  跨页保留的图表视图状态（选中通道、缩放、量程）
│  ├ src/configModel.ts 配置文档 ↔ 表单值、设备类型表、字节统计、行级 diff
│  ├ src/api.ts        Wails 绑定的薄封装
│  └ src/components/   LogPage / ChartPage / VarsPage / ConnectionPage /
│                      ConfigPage + ConfigDevices / ConfigDeviceEditor / ConfigImu /
│                      ConfigDebug / ConfigRecords
├ testdata/golden/     逐字节基线
└ README.md            概要说明
```

---

## 5. 已知问题

| 编号 | 问题 | 状态 | 说明 |
| --- | --- | --- | --- |
| I-1 | 曲线「点数」恒为 0 | **已修复，已验证** | 根因不是建图时机：`updateChart()` 只在「没有采样」分支写过 `pointCount = 0`，正常分支从未赋值，画得再正常点数也是 0。现在按实际绘制点数（阶梯模式为展开后的点数）赋值；离线回归里点数随采样增长（495 → 771）。 |
| I-2 | 关闭演示模式后数据仍在 | **已修复，已验证** | 两个根因：①`stopDemo` 只 `close` 停止通道、不等循环退出，循环可能在 `clear` 之后又推一帧，曲线被重新画出来；②`clear` 后运行时发现的 FireWater 通道仍留在 `channels` 里，通道栏和已选序列不变，看起来"数据还在"。现在 `demoDone` 让 `stopDemo` 等循环真正退出后才发 `clear`，前端 `resetData()` 把通道集合退回配置字段并重置视图量程；打开演示、连接真实串口、演示模式下点「断开」也走同一路径。离线回归验证：关闭演示后通道栏退回 3 个配置字段、点数归 0、采样率 0。 |
| I-3 | 演示模式采样率约 20/s（预期 60/s） | **已修复，已验证** | 后端循环已实测 50 帧遥测 + 10 帧日志 = 60 事件/秒，节拍不是瓶颈。新增 `App.EmittedFrames()` 统计实际推送帧数，图表底栏同时显示「采样/秒」与「发送/秒」：两者都 ≈60 → 已恢复；发送 60 而采样 20 → 丢在 Wails 事件→JS 一段，下一步改批量推送；两者都 20 → 前端把后端拖慢了。离线回归（假后端直接派发事件）里两项都是 60，说明前端处理链路跟得上；真机 exe 上实测两项都 ≈60，Wails 事件通道不丢帧。 |
| I-4 | 阶梯/直线在常见缩放比例下差异为像素级 | **已修复，已验证** | 根因是踩坑 2 的前值保持：FireWater 通道在每条遥测采样上都被填了保持值，于是 1 Hz 方波在 20 s 窗口里也是每 20 ms 一个点，直线连出来和阶梯一样。现在每条采样记录 `hit`（本帧真正携带的通道名），直线模式只在这些点上有值、其余留 `NaN`，由 series 的 `spanGaps` 做两点间插值——这才是"直线"该有的样子。阶梯模式仍走数据层展开。离线回归对比同一 20 s 窗口：直线模式是两个采样点之间的斜线，阶梯模式是每 20 ms 一级的台阶，差异已非像素级。 |
| I-5 | `ega update` 未移植 | **已移植** | 见 §2 与踩坑 15/16；行为对齐 `updater.ts`，唯一差异是合并后不自动重建二进制（Windows 不能覆盖运行中的 exe），改为提示按 README 重建 |
| I-6 | GUI 配置页缺失 | **已修复** | 后端 `internal/config/document.go`（YAML 节点补丁，保住注释/键顺序/空行与 `0x` 写法）+ `configeditor.go`（快照/预览/保存，`revision` 校验，保存后自动 `config.Generate` 并重载 GUI），前端第五页「配置」：左树按「能加什么」列类型目录（概览/主机/设备 10 类含 IMU/Debug 含变量表/测试/覆盖项），右侧概览汇总已配置内容，设备按类型新增并在子视图编辑；滑出式预览抽屉给出行级 diff 与校验问题。改动按顶层分区 `deepEqual` 求差集后整段提交，Go 侧按键就地合并。见踩坑 22–24 |
| I-7 | launcher 仍指向 TS 版 | **已修复** | `ega` / `ega.cmd` 现在优先执行 `_tools/bin/ega.exe`：版本标记 `_tools/bin/ega.version` 与根 `VERSION` 不一致、或二进制缺失时用 `-ldflags` 注入版本本地 `go build`；`VERSION` 带 `-dev` 后缀时总是重建。见踩坑 17/18 |
| I-8 | CI 工作流未验证 | **已决定不做** | 单人项目、只有作者 push，`go vet` / `go test` / `generated check --all` 全部本地自检；`check.yml` 与试做的 `release.yml` 都已删除，发布走本地构建 + `gh release create`（见 `README.md`「发布版本」） |
| I-9 | 应用图标仍是 Wails 默认 | **已修复** | `build/appicon.png` 换成自带图标：深色圆角底板 + 蓝调网格 + 方波脉冲（蓝色 `#7aa2f7`）与两个采样高亮点（绿色 `#a3e635`），与 GUI 主题同色；`build/windows/icon.ico` 由同一张图按 16/24/32/48/64/128/256 生成。踩坑 19 记了 wails 只在 `icon.ico` 缺失时才从 png 生成。 |
| I-10 | `_tools/host` 仍存在 | **已删除** | B4 完成：生成器不再产出 `_tools/host/generated/**`，CMake、setup 脚本、CI、launcher 与文档全部切到 `_tools/studio` / `_tools/bin/ega`，TypeScript 实现已整目录移除 |
| I-11 | 窗口尺寸/位置不记忆 | **已修复** | 新增 `window.go`：默认 1360×860（原来 1480×920 在 1366×768 笔电上放不下），最小 900×560（原 1080×680 偏大）；`startup` 从 `os.UserConfigDir()/ega-forge-studio/window.json` 读回尺寸/位置/最大化状态并 `WindowSetSize` + `WindowSetPosition`，运行中每 2 秒采样一次（最大化/最小化/全屏时跳过，否则会把全屏尺寸当成普通尺寸存下来），`shutdown` 关掉采样并补写一次。几何值不合法（过小、过大、坐标越界、全零）时整份丢弃，回落到默认值。踩坑 20 记了最大化状态为什么要单独存。 |
| I-12 | 演示模式下点「断开」，状态立刻跳回已连接 | **已修复** | 演示模式没有真实串口，`Disconnect` 现在等价于关闭演示；前端回读 `Demo()` 同步开关 |
| I-13 | 演示模式下变量页读写按钮可点，点了只报「串口尚未连接」 | **已修复** | 按钮改为按 `connected && !demo` 禁用，并显示「演示模式（无串口）」 |
| I-14 | 视图拖出数据范围时留一个孤点，读数显示 `0.000 s` + `NaN` | **已修复** | `visible` 为空时仍按 `max(1, …)` 生成了 1 个点。现在直接送空数据并清零点数；`formatValue` 也把 `NaN`/`Infinity` 显示成 `—` |
| I-15 | 切页、换通道、换主题、换连线方式会把缩放/拖动/量程复位 | **已修复，已验证** | 视图状态全在 `ChartPage.vue` 组件内，而 `App.vue` 用 `v-if` 切页 → 组件卸载重建即丢；`toggleChannel`/换主题/换连线方式走 `buildChart()`，而 `destroyChart()` 又把 `viewRange`/`manualYRange`/`autoYRange` 清空。现在状态提到模块级 `chartView.ts`（`ChartViewState`），销毁画布不再动量程，重建后由 `restoreView()` 用 `setScale` 装回。离线回归验证：滚轮缩放后取 `.chart canvas` 像素哈希，切到日志页再切回，哈希不变。 |

### 5.1 没有 WebView2 时怎么验证界面

本机 `ega-studio.exe` 在受限会话里启动即 `0xC0000142 STATUS_DLL_INIT_FAILED`，`PrintWindow` 也抓不到 WebView2 的合成层（抓到的是空白绘图区 + 缺失的工具栏），所以界面行为改用「构建产物 + 假后端」在 headless Edge 里跑：

1. `cd _tools/studio/frontend && npm run build`，用 `frontend/dist`；
2. 把 dist 静态起在 `127.0.0.1`，并在 `index.html` 的 `</head>` 前注入假后端：`window.go.main.App` 复刻 `api.ts` 用到的全部方法，`window.runtime.EventsOn` 复刻事件总线，`SetDemo(true)` 之后按 `app.go` 的 `demoLoop` 每 20 ms 推 1 帧遥测、每 5 帧推 1 条 `attitude: a, b, c` 日志；
3. `msedge --headless=new --remote-debugging-port=<port>` 打开该页，用 CDP `Runtime.evaluate` 点真实 DOM（`.nav-item`、`.channels .channel`、`.page-tools select`、演示开关 checkbox），断言底栏文案（`60 采样/秒 · 发送 60/秒 · 点数 N`）与通道栏集合，再用 `.chart canvas` 的 `getImageData` 像素哈希比较重建前后是否一致。

配置页也走同一套办法：假后端额外实现 `ConfigDocument` / `PreviewConfig` / `SaveConfig`（内存里存 `text` 与 `revision`，并按 `revision` 模拟冲突），就能验证树、表单、增删设备、预览 diff、冲突弹窗与脏切换拦截。

这套办法能覆盖演示开关、直线/阶梯、缩放保持这些纯前端行为；覆盖不到的是 Wails 事件通道本身，所以 I-3 要在装好的 exe 上读「采样/秒 / 发送/秒」。

> headless 页面是 `visibilityState=hidden`，`setTimeout` 被节流到约 1 s：验证异步渲染（比如预览抽屉的「生成中…」→「有改动」）要用轮询等待文案，不能固定 `sleep(300)` 就断言，否则会把节流误判成缺陷。

---

## 6. 踩坑记录（根因与结论）

这些坑都花过时间，记下来避免重复：

1. **uPlot 的事件必须绑在 `root` 而不是 `over`**
   `.u-over` 只是绘图区，X/Y 轴是它的兄弟节点。绑在 `over` 上时，鼠标在坐标轴上
   滚轮/按下都不会触发。一次导致 Y 轴缩放失效，一次导致 Y 轴拖动失效。

2. **两种协议不能直接混进同一个采样数组**
   遥测帧不含 FireWater 通道、FireWater 帧不含遥测通道，交错写入会让每个通道
   每隔几行出现 `NaN`，uPlot 按 NaN 断线 → 曲线碎成点段。解法：前值保持（每条采样
   带上当前已知全部通道的最新值）。

3. **每条采样必须复制通道快照**
   直接存同一个对象引用会被后续写入覆盖，历史值全变成最新值，曲线看起来是直线。

4. **不要每帧整表复制采样**
   `samples.slice()` 在 2 万条时每秒 60 次 = 上百万次对象拷贝，GC 抖动导致卡顿。
   解法：非响应式环形数组 + 版本号通知，上限 8000 条。

5. **Y 轴自动量程要加迟滞**
   每帧按数据重算会让刻度标签持续跳动（频闪）。解法：越界立刻扩，缩到 60% 以下才收。

6. **`setData` 与 `setScale` 要放进 `plot.batch()`**
   否则一帧重绘两次，画面有撕裂感。

7. **深色主题别叠加 `opacity`**
   正文/次要文字本来已经偏灰，再叠 `opacity: 0.75` 会把对比度压到 3:1 以下。
   当前深色主题正文接近纯白（13–19:1），次要文字 ≥7:1。

8. **`wails build` 可能复用旧的 `frontend/dist`**
   一旦 `npm run build` 失败或工作目录不对，exe 里仍是旧前端，表现为"改了没反应"。
   现在每次构建后核对 `frontend/dist/assets/*.js` 的时间戳，界面状态栏也显示构建时间。

9. **组件挂载早于异步配置加载**
   曲线页是默认页，挂载时 `channels` 还是空数组。任何"依赖配置才能建图"的逻辑都必须
   在配置到达后补建，不能只在 `onMounted` 里建一次。

10. **诊断数字必须和它声称的东西严格对应**
    「点数」曾经只在清空分支写 0，正常绘图时从不赋值——界面显示 0，实际曲线是好的，
    于是所有精力都花在"数据没到"上。同理，只报「采样/秒」无法区分「后端没发」「前端
    没收」还是「没画」；现在底栏同时给出后端发送帧率与前端采样率，两个数字一对照就能定位。

11. **GUI 调试别靠肉眼看截图判断「曲线是空的」**
    WebView2 会节流被遮挡/最小化窗口的 `requestAnimationFrame` 与重绘，窗口在后台时
    截图里常常只剩坐标轴。判断数据是否到达要看计数（点数、采样率），不要看像素。

12. **用户可见的界面状态不能活在组件里**
    切换页面用的是 `v-if`，组件卸载后一切 `ref` 归零。凡是"用户调过、希望下次还在"的
    状态（选中通道、连线方式、时间窗、缩放与量程）都要放到模块级 `reactive`，组件只做
    渲染与回写。同理，`destroyChart()` 只该拆画布和监听，不该顺手清视图量程。

13. **前值保持会让「直线」退化成「阶梯」**
    踩坑 2 的前值保持解决了 `NaN` 断线，但把"这一帧没测到"也写成了"还是旧值"。
    离散信号（FireWater）于是每个采样点都有值，直线模式只能连出阶梯。
    解法：采样额外记录本帧命中的通道名（`Sample.hit`），直线模式只在命中点给值，
    其余 `NaN` + `spanGaps` 插值；阶梯模式继续用前值保持的展开逻辑。

14. **停止后台循环要等它真的退出再清状态**
    `close(stop)` 只是"请求停止"，goroutine 可能正卡在 `emit` 里。
    修复 I-2 时先发 `clear` 再 close，残留一帧就把曲线画回来了。
    现在 `stopDemo` 等 `demoDone`（带 1 s 兜底超时）返回后才发 `clear`。

15. **`ega update` 合并完不能顺手重建自己**
    TS 版合并后直接 `npm run build`，因为 Node 脚本不被自己锁住。Go 版不同：Windows 上
    运行中的 `ega.exe` 无法被覆盖，`go build -o` 到自身路径必然失败。
    现在合并完只替换二进制：从该标签的 Release 下载 CLI，前端依赖属于开发者构建流程，
    用户端不再跑 `npm ci`，也不再要求 Go 或 Node 工具链。

16. **版本检查要缓存在 `.git` 里，并且只在命令之后跑**
    `git ls-remote --tags` 走网络，实测首次约 9 s（走代理），所以结果写进
    `.git/ega/update-check.json` 并把有效期设为 24 小时，第二次起 0.15 s。
    检查放在命令成功之后，任何失败（离线、无 upstream、标签格式异常）都静默跳过，
    不能用它影响正常命令的退出码；脚本要稳定延迟时加 `--no-update-check` 或
    `EGA_NO_UPDATE_CHECK=1`。

17. **`.cmd` 文件必须是纯 ASCII，而且要用 CRLF**
    `cmd.exe` 按 ANSI 代码页解析批处理文件：UTF-8 写的中文注释和 `echo` 会变成
    杂散命令（表现为启动时喷一句「系统找不到指定的路径。」，但脚本还能跑下去），
    纯 LF 则会把整行切碎（`go build` 变成 `go build。/rem: unknown command`）。
    现在 `ega.cmd` 只写英文提示、用 CRLF；中文提示留给 `ega`（sh）和 Go 程序本身。

18. **launcher 的缓存键是 `VERSION`，不是源码修改时间**
    `_tools/bin/ega.version` 记录装进去的版本；与根 `VERSION` 相同就直接复用。
    所以非 `-dev` 版本下改了源码不会自动重建——迁移期请把 `VERSION` 写成
    `x.y.z-dev`（每次都重建），或者手动删 `_tools/bin/ega.exe`。
    `ega update` 合并后 `VERSION` 变了，下一次运行 launcher 会自己重建，这条闭环是通的。

19. **wails 只在 `icon.ico` 缺失时才从 `appicon.png` 生成图标**
    改了 `build/appicon.png` 直接 `wails build`，产物里的图标还是旧的那张——
    因为 `build/windows/icon.ico` 已存在，wails 原样拿来用。
    正确做法是从新 png 重新生成 ico（多尺寸 16/24/32/48/64/128/256）后再构建，
    两者一起提交，否则换台机器构建出来又是默认图标。

20. **最大化时 `WindowGetSize` 返回的是全屏尺寸**
    如果无脑每秒把当前尺寸存下来，用户点一次最大化再关窗口，下次启动就会
    打开一个「铺满屏幕的普通窗口」（不可拖动、任务栏外伸），看起来像窗口卡死。
    所以采样时跳过 maximised/fullscreen/minimised，只记普通态尺寸/位置，
    最大化状态单独存一个布尔，启动时先 `WindowSetSize` 再 `WindowMaximise`。

21. **按需注册的通道关闭后必须从「前值保持」里摘掉**
    原始字节通道是运行时才出现的，关掉开关只从通道栏移除还不够：`carriedValues`
    里还留着上一轮的字节值，重新打开时新曲线前面会多出一段平线（用户会以为设备
    一直在发同样的字节）。关闭时要同时 `delete` 这些键、清空「已注册消息 ID」白名单，
    否则重新打开时还会沿用旧的命名上限判断。

22. **yaml.v3 编码回去会改掉用户文件的排版**
    直接 `yaml.Marshal` 得到的是「自己能解析」的 YAML，不是「用户写的那份」：
    `robot.yaml` / `test.yaml` 是 CRLF，输出变成 LF；所有空行被删；文档头注释后
    凭空多一个空行。逐字节比对立刻失败，而配置文件的 diff 噪音会掩盖真实改动。
    现在的做法：读入时把带 CR 的行尾归一成 LF → `yaml.NewEncoder` + `SetIndent(2)`
    → `normalizeDocumentText` 按原排版补回顶层键/顶层注释前的空行 → 再按原文件
    还原 CRLF。两份文件未编辑时 `Text()` 与磁盘内容**完全一致**（结论已固化为
    `TestDocumentRoundTripIsByteExact`）。

23. **JSON 字面量经 yaml.v3 解析会带 FlowStyle，直接写回是一行**
    前端提交的是 JSON，`yaml.Unmarshal` 把 `{...}` 解析成 `FlowStyle`，追加新设备
    会写成 `claw: {type: dji_motor_group, tx_id: 496}`，而且十进制 `496` 破坏了文件里
    统一的 `0x` 写法。现在 `prepareNewNode` 递归清掉 `FlowStyle`（空映射/空序列保留，
    写成 `{}`/`[]`）、去掉 JSON 字符串的 `DoubleQuotedStyle`，再按键名决定十六进制宽度
    （`tx_id`/`rx_id`/`rx_ids` 三位，`debug.messages` 两位）。合并标量时语义相同就一个
    字节都不动——`0x200` 不会被改写成 `512`。

24. **校验失败与 revision 冲突不能用 Go 的 error 返回**
    Wails 绑定返回 `error` 时前端只拿到异常，拿不到结构化的返回值，于是没法显示
    问题清单、也没法弹「重新加载 / 覆盖保存」。所以 `SaveConfig` 把这些都表达成
    `ConfigSaveResult.Status`（`saved` / `invalid` / `conflict`），只有真正的 IO 失败
    才返回 error。同理，前端不要整篇重建 YAML：按顶层分区 `deepEqual` 求差集，
    只提交改过的分区，Go 侧按键就地合并，GUI 不认识的字段与注释自然保住。

---

## 7. 待办（按优先级）

### A. 日常调试（建议先做）

- A1 记录与回放：**已决定不做回放**，只保留导出（已完成）
- ~~A2 曲线增强：原始字节通道（按消息 ID 拆字节）、多消息同屏~~ —— **已完成**（2026-10-29）
  （曲线页「原始字节」开关；通道名 `消息名.bN`，未配置的名字回落 `0xNN.bN`；上限 4 条消息 × 16 字节；默认关闭并记住选择）
- A3 小打磨：~~窗口尺寸记忆~~（I-11 已修复）、~~应用图标~~（I-9 已修复）、~~更多快捷键~~（Ctrl+1..4 切页、F1 / `?` 快捷键表、Esc 关弹窗）—— **已完成**（2026-10-29）

### B. 迁移收尾（必须做）

- ~~B1 `ega update` 移植（git merge + 备份 ref + 冲突 continue/abort）~~ —— **已完成**（2026-10-28）
- ~~B2 launcher 切换：`ega.cmd` / `ega` 指向 `_tools/bin`，含「无二进制则本地构建」~~ —— **已完成**（2026-10-28）
- B3 `ega fetch --bundle`：离线包，供无网络现场使用
- ~~B4 删除 `_tools/host`，并把 CMake / `setup.bash` / `setup.ps1` / CI / 文档全部切到 Go~~ —— **已完成**（2026-10-28）
  （`CMakeLists.txt` 改为 `go build` 后调用生成器，`debug shell` 已确认不移植）

### C. 配置页（工作量最大，可最后做）

- ~~C1 `document.go`：YAML 节点补丁（保注释、键顺序、GUI 不编辑的段）+ revision 校验 + 预览~~ —— **已完成**（2026-10-29）
  （`OpenDocument` / `Apply` / `Check` / `Save(expectedRevision)`；往返逐字节一致；`configeditor.go` 提供快照、预览与保存绑定）
- ~~C2 GUI 配置表单：设备 / 变量 / 遥测 / 覆盖项~~ —— **已完成**（2026-10-29）
  （左树分区 + 表单 + 滑出预览 diff + `Ctrl+S`；设备按 `type` 切换字段，电机组带接收 ID/反向/减速比，`board_comm_*`/`usb` 带协议字段表）

---

## 8. 常用命令

```bash
# 测试与静态检查
cd _tools/studio && go vet ./... && go test ./...

# 构建 CLI（版本号必须注入）
go build -trimpath -ldflags "-s -w -X egaforge/studio/internal/cli.Version=$(cat ../../VERSION)" -o ../../bin/ega ./cmd/ega

# 构建 Windows GUI（需要 wails CLI 与 Node）
wails build -clean

# 无硬件验证界面
build/bin/ega-studio.exe --demo
```

> Wails CLI 安装：`go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.0`
> （注意：国内代理的 `@latest` 可能解析到旧版本 v2.5.0，务必显式指定版本）