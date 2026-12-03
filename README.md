# CastDeck

让 Windows、macOS、Linux 电脑成为局域网媒体投屏接收端的**原生 Go 实现**（本仓库唯一主项目）。

CastDeck 是 [Macast](https://github.com/xfangfang/Macast) 的原生 Go 重写版：核心只用 Go 标准库，协议与渲染器以**独立插件二进制**形式按需下载安装，装多少用多少、卸载即释放磁盘空间。

## 特性

- **精简核心**：单一原生主程序（DLNA + MPV 渲染器 + 内嵌 Web 设置台），仅依赖标准库。
- **插件化扩展**：协议 / 渲染器拆成独立插件进程，经远程插件目录下载安装、卸载彻底释放（AirPlay 的 UxPlay 辅助组件随插件走）。
- **DLNA/UPnP**：SSDP 组播发现 + SOAP 控制 + GENA 事件回调。
- **B 站 NVA 弹幕投屏**（`bilibili` 插件）：二进制长连接帧、XML→ASS 弹幕、DASH 1080P+ 分轨、倍速与自动下集。
- **AirPlay**（`airplay` 插件）：内置 UxPlay，支持 iPhone/iPad/Mac 屏幕镜像、AirPlay 音频与 HLS 视频。
- **MPV 渲染器**：JSON IPC 双向同步，延迟挂载外挂音轨/字幕，Windows NVIDIA RTX VSR/HDR。
- **内嵌 Web 设置台（`/`）与手机遥控（`/remote`）**：`go:embed`，Loopback + CSRF / PIN 鉴权。
- **协议多选**：DLNA / AirPlay / B 站等可同时启用，托盘菜单与设置页由统一的启用列表驱动。

## 架构

- **主程序**（`cmd/castdeck`）：监听局域网、管理协议与渲染器生命周期、提供 Web 设置台与遥控 API。
- **插件**（`cmd/plugins/castdeck-plugin-*`）：独立二进制。主程序通过 `internal/pluginrpc` 与插件进程通信（含 NVA 代理），由 `internal/pluginmgr` 负责下载、安装、启动与卸载。
- **插件仓库**：插件二进制与 `index.json` 目录发布在独立仓库 [lemonevo/CastDeck-plugins](https://github.com/lemonevo/CastDeck-plugins) 的 Release 中；主仓库只保留插件**源码**与离线目录快照 `plugin-catalog/index.json`。

## 插件

设置页「插件」标签默认从远程目录（`raw.githubusercontent.com/lemonevo/CastDeck-plugins/main/index.json`）拉取可安装插件：

| 插件 | 类型 | 平台 | 说明 |
| --- | --- | --- | --- |
| 哔哩哔哩投屏（Bilibili 投屏）`bilibili` | 协议 | darwin, win32, linux | B 站客户端显示为「我的小电视(有弹幕)」，支持弹幕、倍速、1080P |
| AirPlay 投屏（镜像与视频）`airplay` | 协议 | darwin, win32, linux | 基于 UxPlay，支持屏幕镜像、AirPlay 音频与 HLS 视频 |
| IINA 播放器 `iina` | 渲染器 | darwin | 用 IINA 播放（基于 mpv，体验接近内置 MPV） |
| PotPlayer 播放器 `potplayer` | 渲染器 | win32 | 用 PotPlayer 播放，仅支持播放/停止 |
| 直播播放器 `live` | 渲染器 | darwin, win32, linux | 基于 MPV 的直播流渲染器（IPTV / 直播频道） |
| 网页播放器 `web` | 渲染器 | darwin, linux, win32 | 用浏览器接收媒体地址（下载文件、播放 m3u8） |
| 树莓派 FM 发射 `pifm` | 渲染器 | linux | 树莓派 FM 音频发射，仅适合树莓派 |

> 安装：设置页「插件」→ 选择插件 →「安装」，装好后主程序会自动拉起插件；卸载会删除插件目录并从启用列表移除该协议。
> 插件源码在 `cmd/plugins/`（Go）。`plugins/*.py` 是上游 Macast 的**历史 Python 镜像**，仅作参考，不是本项目的 Go 插件源码。

## 目录结构

```
.
├── go.mod                       # Go 模块（module castdeck）
├── cmd/
│   ├── castdeck/                # 主程序 CLI 入口（含 macOS 托盘）
│   └── plugins/                 # 插件源码：castdeck-plugin-<id>
├── internal/                    # 核心包（仅标准库）
│   ├── config/ state/ ssdp/ protocol/ renderer/ server/
│   ├── pluginmgr/               # 远程插件下载 / 安装 / 卸载
│   └── pluginrpc/               # 主进程 ↔ 插件进程 RPC（含 NVA 代理）
├── plugin-catalog/index.json    # 插件目录快照（供离线/发布使用）
├── plugins/                     # 上游 Python 镜像（历史参考，非 Go 插件源码）
├── scripts/
│   ├── build_go.sh              # 五端交叉编译 + macOS .app/DMG
│   └── build_plugins.sh         # 构建插件 tar.gz + 生成 index.json
└── .github/workflows/           # test.yml（测试）、release.yml（DMG 发布）
```

## 构建与运行

```bash
# 本机运行（仅 DLNA，默认）
go run ./cmd/castdeck

# 强制打开 AirPlay / B 站协议开关
# 注意：协议逻辑在插件里，需先在设置页安装对应插件
go run ./cmd/castdeck -airplay -nva

# 五端交叉编译（macOS arm64/amd64、Windows amd64、Linux amd64/arm64）+ macOS .app/DMG
bash scripts/build_go.sh dist/go

# 构建插件二进制并生成带 SHA256 的 index.json
bash scripts/build_plugins.sh            # 产物输出到 dist/plugins
```

CLI 参数：`-port`、`-name`、`-config`、`-mpv`、`-airplay`、`-nva`、`-dry-run`、`-version`。

- `-airplay` / `-nva` 仅强制打开对应协议开关；实际协议实现来自已安装的 `airplay` / `bilibili` 插件，未安装时会在日志中提示。
- `-dry-run` 使用空渲染器（NoopRenderer），便于无播放器环境下调试协议与 Web 界面。

## 依赖

- 主程序：无需外部运行时，单文件即可运行。
- **DLNA 播放**：需要本机安装 [`mpv`](https://mpv.io)（默认从 `PATH` 查找，可用 `-mpv` 指定）。
- **AirPlay**：由 `airplay` 插件随包提供 UxPlay，无需单独安装。
- **B 站投屏**：由 `bilibili` 插件提供，无额外依赖。

## 配置与日志

配置文件为 `castdeck_setting.json`，位于各系统的用户配置目录：

| 系统 | 配置目录 |
| --- | --- |
| macOS | `~/Library/Application Support/CastDeck/` |
| Windows | `%AppData%\CastDeck\` |
| Linux | `~/.config/CastDeck/` |

- 插件安装到 `<配置目录>/plugins/<id>/`（含 `manifest.json` 与插件二进制）。
- 运行日志：`<配置目录>/nva-plugin.log`。

## 发布说明

- **主仓库**：打 `v*` tag 或手动触发 `release.yml`，构建并发布 macOS DMG（`CastDeck-<版本>-macos-arm64.dmg`）。
- **插件仓库**：[lemonevo/CastDeck-plugins](https://github.com/lemonevo/CastDeck-plugins) 的 CI 检出本仓库源码，运行 `scripts/build_plugins.sh` 构建插件并发布到该仓库 Release，同时回写其 `index.json`。
- 插件下载使用 `releases/latest`，因此插件 Release 需以**非 prerelease** 发布，`latest` 才能正确解析。

## 测试

```bash
go vet ./...
go test -race ./...
```

`test.yml` 会在 `ubuntu-latest` 与 `macos-latest` 上运行 vet、单元测试与交叉编译。

## 许可

GPL-3.0-or-later。详见 [LICENSE](LICENSE) 与 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
