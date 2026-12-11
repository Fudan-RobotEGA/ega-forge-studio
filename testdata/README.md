# 测试数据

## config/

保存配置校验器的错误样例与期望错误输出基线：

- `broken.yaml`：包含多类配置错误的样例文件。
- `broken.errors.txt`：对应的期望校验错误列表，由 `internal/config/config_test.go` 中的 `TestBrokenFixtureErrors` 校验。

其余单元测试（`egaproject.toml` 解析、目标驱动、Bench 场景、受管路径同步等）均在 `t.TempDir()` 中自包含构造测试目录，不依赖外部仓库快照或 `references/`。
