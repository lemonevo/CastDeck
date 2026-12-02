# Macast RTX Edition — Python 转 Go 交接文档（AI 续接指南）

> 本文档用于将 **Macast RTX Edition** 的 Python → Go 重构工程无缝交给下一位 AI 继续执行。  
> 当前仓库根目录：`/Users/apple/Desktop/Macast-RTX-Edition`  
> Go 工程目录：`/Users/apple/Desktop/Macast-RTX-Edition/go`（`go.mod`：`module macast-rtx`，`go 1.22`）

---

## 1. 当前总体状态（Stages 1–6B & 6A 已完成并验证）

Go 版本目前已经是**核心零第三方依赖、可独立编译运行**的完整后端：
- 支持 **DLNA/UPnP**（SSDP 组播发现 + SOAP 控制 + GENA 事件回调）
- 支持 **MPV JSON IPC 渲染器**（含 Windows NVIDIA RTX VSR/HDR 参数与延迟挂载外挂音轨/字幕）
- 支持 **AirPlay（UxPlay 伴随守护）**（独立 MAC、固定避让端口、macOS 关窗与切网自动重置）
- 支持 **B 站 NVA 弹幕投屏协议**（二进制长连接帧、XML→ASS 弹幕转换、DASH 1080P+ 分轨）
- 内嵌（`go:embed`）**Web 设置台（`/`）与手机遥控器（`/remote`）**
- 已接入 **GitHub Actions**（`.github/workflows/test.yml`）与五端交叉编译脚本（`scripts/build_go.sh`）

**现有 Python 代码（`macast/`、`macast_renderer/`、`plugins/`）目前完整保留且可正常运行**，Go 代码全部隔离在 `go/` 下，互不干扰。

---

## 2. 已完成模块与文件映射清单

### 2.1 Go 目录结构与职责

| Go 文件 | 对应原 Python 模块 | 已实现能力与说明 |
| :--- | :--- | :--- |
| `go/go.mod` | — | `module macast-rtx`，`go 1.22`，**核心零第三方依赖** |
| `go/cmd/macast/main.go` | `Macast.py` / `macast/macast.py` | CLI 入口，支持 `-port`、`-name`、`-config`、`-mpv`、`-airplay`、`-nva`、`-dry-run`、`-version`；自动读取配置中的 `Extra_Protocols`；`signal.NotifyContext` 优雅退出 |
| `go/internal/config/config.go` | `macast/utils.py` (`Setting`) | 读写 `macast_setting.json`，校验核心字段；**未知插件字段保存在 `Settings.Extra` 中并在 `Save()` 时无损合并写回**；提供 `ListNetworkInterfaces`、`ActiveIPv4Addresses`、6 位遥控 PIN 生成 |
| `go/internal/state/state.go` | `macast/protocol.py` (状态存储) | 线程安全 `Store`（`Snapshot` / `Update` / `Subscribe`），维护 `Title`、`URL`、`Position`、`Duration`、`Volume`、`Mute`、`Speed`、`DisplaySubtitle`、`TransportState`、`TransportStatus` |
| `go/internal/ssdp/ssdp.go` | `macast/ssdp.py` | `239.255.255.250:1900` UDP 组播监听、6 条标准 UPnP MediaRenderer 服务记录、按请求方子网匹配本机 IPv4 响应 `M-SEARCH *`、30s `ssdp:alive` 心跳与退出 `ssdp:byebye` |
| `go/internal/protocol/protocol.go` | `macast/protocol.py` (`Protocol`) | 定义 `Protocol`、`HTTPProtocol`、`CompanionProtocol` 接口 |
| `go/internal/protocol/dlna.go` | `macast/protocol.py` (`DLNAProtocol` / `DLNAHandler`) | 内嵌 `go/internal/protocol/xml/*`（3 个 SCPD XML + `SinkProtocolInfo.csv`）；完整处理 `/description.xml`、`/dlna/*.xml`、SOAP Action 分发、GENA `SUBSCRIBE`/`UNSUBSCRIBE` 及同源 IP 防 SSRF 校验 |
| `go/internal/renderer/renderer.go` | `macast/renderer.py` | 定义 `Renderer` 接口（含 `SetAudioFile`）与 `NoopRenderer` |
| `go/internal/renderer/mpv.go` | `macast_renderer/mpv.py` | 跨平台查找 `mpv`、构建全套参数、启动进程监督；JSON IPC 双向同步；`file-loaded` 延迟执行 `audio-add`/`sub-add`；退出清理 IPC socket |
| `go/internal/renderer/ipc_unix.go` / `ipc_windows.go` | `macast_renderer/mpv.py` | Unix Domain Socket 与 Windows Named Pipe 平台隔离封装 |
| `go/internal/renderer/rtx.go` | `macast_renderer/rtx.py` | Windows `nvidia-smi` 检测 RTX GPU，生成 `--hwdec=d3d11va`、`--vo=gpu-next`、`--gpu-api=d3d11`、`--target-colorspace-hint=yes` |
| `go/internal/airplay/airplay.go` | `plugins/airplay.py` (v0.32) | 监督 `uxplay` 子进程；macOS 稳定本地管理 MAC（`-m`）；自动探测 3 连续空闲端口块（`7200/7210/...`）；`-hls`/`-nofreeze` 自动降级；macOS 关窗（`window_closed`）与断连自动重置；每 5s 监控局域网 IP 变化并自动重启 `uxplay` |
| `go/internal/nva/wire.go` | `plugins/nirvana.py` (`NVAConectionBaseHandler`) | NVA 二进制帧编解码（`0xe0` / `0xc0` / `0xe4`）与流式粘包/拆包解析 |
| `go/internal/nva/danmaku.go` | `plugins/nirvana.py` (`DanmakuManager`) | B 站 XML 弹幕下载与 ASS 转换（脏字符转义、ID 入 Name 字段、非法时间戳过滤、按 `cid` 独立文件） |
| `go/internal/nva/bilibili.go` | `plugins/nirvana.py` (`NetworkManager` / `request_play_url`) | MD5 签名与 `fnval=16` DASH 1080P+ 音视频分轨优先解析（凭据从 `MACAST_NVA_APPKEY`/`MACAST_NVA_APPSEC` 读取） |
| `go/internal/nva/nva.go` | `plugins/nirvana.py` (`NVAHandler` / `NVAProtocol`) | `/dlna/NirvanaControl.xml` 与 `/nva/` HTTP Hijack 长连接会话；`Play`/`PlayUrl`/`SwitchQn`/`SwitchDanmaku`/`SwitchSpeed`/`Seek` 及状态推送 |
| `go/internal/server/web.go` + `web/` | `macast/xml/*` + `macast/assets/*` | `go:embed` 内嵌 `settings_rtx.html`、`remote.html` 及 `settings/remote` CSS/JS/PNG |
| `go/internal/server/server.go` | `macast/server.py` + `Handler` | `net/http` 服务 + Gzip + 安全响应头；`/`（Loopback + CSRF）、`/remote`、`/remote-api`（PIN 鉴权）、`/api?query=...`、`/healthz` |

### 2.2 已编写的 Go 单元测试
- `go/internal/config/config_test.go`（2 项）
- `go/internal/ssdp/ssdp_test.go`（2 项）
- `go/internal/protocol/dlna_test.go`（3 项）
- `go/internal/renderer/mpv_test.go`（2 项）
- `go/internal/airplay/airplay_test.go`（3 项）
- `go/internal/server/server_test.go`（3 项）
- `go/internal/nva/nva_test.go`（3 项）

---

## 3. 架构约定与避坑要点（下一位 AI 必读）

1. **核心包坚持零第三方依赖**：`go/internal/*` 仅使用 Go 标准库。若后续添加系统托盘 GUI（需要 CGO 或系统框架绑定），请放在独立的 `go/cmd/macast-tray/` 或通过 build tag（如 `//go:build tray`）隔离，确保 `go/cmd/macast` 无 CGO 交叉编译（`CGO_ENABLED=0`）始终可用。
2. **macOS Unix Socket 路径长度限制**：`macast_mpv_<hex>.sock` 必须放在 `/tmp`（见 `defaultIPCPath()`），不能用 `os.TempDir()`（macOS 下 `/var/folders/...` 加子目录可能超过 `sun_path` 104 字节限制导致 `bind: invalid argument`）。
3. **配置文件双向兼容**：Go 与 Python 共用 `macast_setting.json`。新增任何配置字段时，注意不要破坏 `Settings.Extra` 对未知插件键的透传。
4. **安全与鉴权边界**：
   - `/` 和 `/api` 必须保持 `isLoopbackRemote` 限制，写操作必须校验 `X-Macast-CSRF`。
   - `/remote-api` 必须校验 `X-Macast-Remote-Pin`（使用 `subtle.ConstantTimeCompare`）。
   - DLNA GENA `CALLBACK` 必须经过 `CallbackMatchesRemote` 同源 IP 校验防 SSRF。
   - NVA 签名凭据不硬编码在 Go 源码中，保持从环境变量 `MACAST_NVA_APPKEY` / `MACAST_NVA_APPSEC`（或配置文件扩展字段）读取。
5. **沙盒/测试环境注意**：在自动化环境中不要直接执行 `uxplay` 或启动真实 GUI `mpv`（会卡在 XPC/窗口系统），渲染器与协议测试应使用 `net.Pipe()`、`httptest` 与 `NoopRenderer`。

---

## 4. 待下一位 AI 继续完成的任务列表（按优先级排序）

### 任务 A（最高优先级）：跨平台桌面托盘 / 菜单栏（`go/cmd/macast-tray`）
- **目标**：对标 `macast/gui.py` 与 `macast/macast.py`，为 Go 版提供顶部菜单栏（macOS）/ 系统托盘（Windows/Linux）控制入口。
- **需要实现的菜单项与交互**：
  - 托盘图标（内嵌 `macast/assets/menu_light*.png` / `menu_dark*.png` / `icon.ico`）
  - 设备名称与当前连接状态显示、打开 Web 设置台（浏览器打开本地 `127.0.0.1:<port>` 根路径）
  - 播放器快捷控制（播放/暂停、停止、画面尺寸/位置/置顶、硬件解码、Windows RTX VSR/HDR 开关）
  - 协议与并行开关（DLNA、AirPlay 伴随、B 站 NVA）
  - 语言切换（跟随系统 / 中文 / English）与退出（优雅关闭 `ctx` 并清理 `mpv` / `uxplay` 子进程）
- **实现建议**：评估轻量级跨平台托盘库（如 `systray`）或按平台编写极简原生封装（macOS `AppKit` / Windows `Shell_NotifyIcon`），务必保留无托盘纯 CLI 模式（`cmd/macast`）可无 CGO 交叉编译。

### 任务 B：完善 Web 设置台与后台的动态联动
- **现状**：`go/internal/server/server.go` 已支持保存设置（`save-launch-param`）、切换语言（`set-language`）、切换并行协议（`toggle-extra-protocol`）和返回 `api?query=...`。
- **待补齐项**：
  1. **保存设置 / 切换协议后热重载**：目前保存后仅落盘，尚未触发运行时组件（SSDP 友好名、MPV 参数、AirPlay 启停、NVA 启停）热重启。
  2. **内置渲染器/协议列表暴露给 `plugin-info`**：让设置页里的“组件管理”能看到 Go 内置支持的 `MPV`、`DLNA`、`AirPlay`、`Bilibili NVA` 状态并支持 `activate-plugin` 切换。
  3. **静态资源同步**：确认 `go/internal/server/web/` 与 `macast/xml/`、`macast/assets/` 在最终切换前保持一致，避免双份漂移。

### 任务 C：B 站 NVA 协议与渲染器细节对齐
- **NVA 分集列表与自动连播**（对应 `plugins/nirvana.py` 中的 `get_video_info` 与 `NO_MEDIA_PRESENT` 切下一集）：在 `go/internal/nva/` 补齐 `/x/tv/card/view_v2` 解析与 `state.StateNoMediaPresent` 自动切集。
- **NVA 服务发现兼容**：确认 `SSDP` 在开启 NVA 时可在 `/description.xml` 中注入 `<service>NirvanaControl</service>` 及对应 `<X_brandName>` 等扩展头（参考 `plugins/nirvana.py` 的 `NVAHandler.build_description`）。
- **其他可选渲染器**（按需）：若用户需要 IINA（`plugins/iina.py`）、PotPlayer（`plugins/potplayer.py`）或 Web 浏览器播放（`plugins/web.py`），可在 `go/internal/renderer/` 下分别实现 `Renderer` 接口。
- **Windows RTX 检测增强**（`go/internal/renderer/rtx.go`）：在 `nvidia-smi` 不可用时，可补充 Windows `EnumDisplayDevicesW` / 注册表检测兜底（参考 `macast_renderer/rtx.py`）。

### 任务 D：正式切换与收尾（全部验收通过后）
- 更新 `README.md` 与 `MACOS_PORTING_PROGRESS.md`，补充 Go 版启动/打包说明。
- 执行真实设备端到端验收：手机 DLNA 投屏、iPhone AirPlay 镜像、B 站弹幕投屏、手机 `/remote` 遥控、Web 设置台保存与重启。
- 确认无误后，可将主发布产物切换为 `scripts/build_go.sh` 输出的原生二进制/安装包。

---

## 5. 交接验收命令（每次改动后必跑）

```bash
# 1. Go 静态检查 + 竞态测试（须全绿）
cd /Users/apple/Desktop/Macast-RTX-Edition/go
go vet ./...
go test -race -v ./...

# 2. 五端交叉编译 + macOS .app 打包验证
cd /Users/apple/Desktop/Macast-RTX-Edition
bash scripts/build_go.sh /tmp/macast-go-dist

# 3. 本地试运行 CLI 版（DLNA + AirPlay + NVA 全开）
cd /Users/apple/Desktop/Macast-RTX-Edition/go
go run ./cmd/macast -airplay -nva

# 4. 如仍同时维护 Python 代码，确保 Python 测试也全绿
cd /Users/apple/Desktop/Macast-RTX-Edition
/opt/homebrew/bin/python3.12 -W error -m py_compile macast/*.py macast_renderer/*.py plugins/*.py
/opt/homebrew/bin/python3.12 -m unittest discover -s tests -v
```
