# EGA Forge Studio

EGA Forge 上位机（Host CLI `ega` 与桌面端 `ega-studio`）的二进制发布仓库，
由私有仓库 `Fudan-RobotEGA/EGA-Forge` 的发布脚本同步。

## 下载

每个 Release 提供三个资产，标签与固件仓库的 `VERSION` 一致（如 `v0.2.1`）：

| 资产 | 用途 |
| --- | --- |
| `ega.exe` | Windows Host CLI |
| `ega` | Linux（amd64）Host CLI |
| `ega-studio.exe` | Windows 桌面端 |

固件仓库的环境向导（`_tools/setup.ps1` / `_tools/setup.bash`）与 `ega update`
默认匿名从这个仓库下载，**不需要 GitHub 令牌**。也可以直接点击 Release
里的资产手动下载，放到固件仓库根目录即可（文件名不要改）。

## 许可

本仓库的二进制与上位机源码以 [Apache License 2.0](LICENSE) 发布。
固件（`app/`、`_ega/`、`_bench/`、`config/` 等）不在本仓库范围内，仍为内部专有代码。
