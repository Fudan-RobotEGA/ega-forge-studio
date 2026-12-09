# 测试数据

## project/

独立测试工程，配置快照取自 `Fudan-RobotEGA/EGA-Forge`：

- 来源提交：`b1c0e83ef5fa5ffdc07eee355a6d4c23b49f0530`
- 固件版本：`0.4.1`
- 快照文件：`config/targets/*.yaml`、`config/schema/project.schema.yaml`、
  `config/fsm/*.md`、`app/main.cpp.template`、`VERSION`
- 文本统一为 LF，并清理状态图中的行尾空格；CRLF 保存行为由测试单独构造并验证。

`CMakeLists.txt` 是测试与离线演示用的项目识别标记。完整固件、HAL、
CubeMX 覆盖项引用的源文件和编译预设由 EGA-Forge 仓库提供。

测试直接读取只读配置快照，需要写入时先复制到 `t.TempDir()`。
Studio 独立克隆或作为 `_tools/studio` 子模块检出时，使用相同的数据；
常规测试只需当前仓库与 Go 工具链。

更新样例时，同时审查 YAML、schema、Go 与前端设备型号表的一致性，
再检查生成器快照。保持样例内设备名称与已有测试断言一致。
`project/VERSION` 仅描述快照来源，工具发布版本由构建参数注入。

## golden/

`robot/app/generated/` 与 `test/bench/generated/` 保存生成器的逐字节基线。
通常测试只读这些文件。仅在有意改变配置或生成器输出时更新：

```powershell
$env:EGA_GOLDEN_WRITE = '1'
go test ./internal/config -run '^TestGeneratedFilesMatchGolden$'
Remove-Item Env:EGA_GOLDEN_WRITE
```

Bash：

```bash
EGA_GOLDEN_WRITE=1 go test ./internal/config -run '^TestGeneratedFilesMatchGolden$'
```

更新后审查 `git diff -- testdata/golden`，再运行 `go test ./...`。
校验错误基线另见 `internal/config/testdata/`。
