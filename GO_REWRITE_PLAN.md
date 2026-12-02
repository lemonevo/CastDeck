# Macast RTX Edition — Go 语言重构蓝图

## 1. 重构目标

- **单一原生二进制**：摆脱 Python 运行时、CherryPy、lxml、netifaces 等重型依赖，编译为单文件可执行程序，启动时间 < 50ms、常驻内存 < 20MB。
- **核心零第三方依赖**：核心引擎（配置、状态机、HTTP 服务、SSDP 广播、DLNA SOAP、MPV IPC、UxPlay 守护）全部基于 Go 标准库实现，编译快、跨平台（macOS / Windows / Linux）零折腾。
- **100% 配置与协议兼容**：
  - 兼容现有 `macast_setting.json` 配置字段与目录结构。
  - 完整保留 DLNA/UPnP、LAN 手机遥控（`/remote` + PIN）、Web 设置台（`/` + CSRF + Loopback 限制）以及 AirPlay 并行伴随模式。
- **渐进式平滑迁移**：Go 代码先独立维护在 `go/` 目录，每完成一个阶段即可独立编译运行与单元测试，全功能对齐后再切换主入口，不影响现有 Python 版本日常使用。

## 2. 目录与模块映射

| 原 Python 模块 | 新 Go 包路径 | 职责说明 |
| :--- | :--- | :--- |
| `macast/utils.py` | `go/internal/config` | 配置文件读写、默认值校验、网卡列表与 IP 变化检测 |
| `macast/protocol.py` (状态部分) | `go/internal/state` | 线程安全播放状态存储（播放/暂停/进度/音量/字幕）与事件订阅 |
| `macast/renderer.py` + `macast_renderer/mpv.py` | `go/internal/renderer` | `Renderer` 接口定义、MPV JSON IPC 控制器、RTX VSR/HDR 适配 |
| `macast/ssdp.py` | `go/internal/ssdp` | UPnP SSDP 组播发现（`239.255.255.250:1900`）与心跳广播 |
| `macast/protocol.py` (DLNA SOAP) | `go/internal/protocol` | `Protocol` 接口、DLNA SOAP Action 分发与 GENA 事件推送 |
| `plugins/airplay.py` | `go/internal/airplay` | UxPlay 子进程守护（独立 MAC、固定避让端口、macOS 关窗与切网自动重置） |
| `macast/server.py` + `Handler` | `go/internal/server` | 原生 `net/http` 服务、Gzip、安全响应头、Web 设置台与远程遥控 API |
| `macast/macast.py` + `Macast.py` | `go/cmd/macast` | 程序主入口、优雅退出（`signal.NotifyContext`）与服务编排 |

## 3. 分阶段实施路线

1. **阶段 1（已完成）**：建立 Go 工程总体框架（`go.mod`、核心接口、配置层、状态层、HTTP 服务骨架、CLI 入口与首批单元测试）。
2. **阶段 2（已完成）**：移植 SSDP 组播服务（`internal/ssdp`）与完整 DLNA SOAP / GENA 事件回调（`internal/protocol`）。
3. **阶段 3（已完成）**：移植 MPV JSON IPC 渲染器（`internal/renderer/mpv.go`）与 RTX Video VSR/HDR 支持。
4. **阶段 4（已完成）**：移植 AirPlay/UxPlay 伴随协议守护器（`internal/airplay`），内置独立 MAC、端口避让、关窗与切网自动重置。
5. **阶段 5（已完成）**：内嵌（`go:embed`）现代化 Web 设置台与手机遥控前端资源，补齐设置保存/语言切换/插件开关接口。
6. **阶段 6B（已完成）**：移植 B 站 NVA 弹幕协议（`internal/nva`）及 DASH 1080P 外挂音轨挂载支持。
7. **阶段 6A（已完成）**：接入 GitHub Actions Go 测试/多平台交叉编译工作流（`.github/workflows/test.yml`）与一键打包脚本（`scripts/build_go.sh`）。
8. **阶段 7（按需）**：跨平台桌面托盘菜单栏（`cmd/macast-tray`）与正式切换默认运行时。
