# CastDeck

让 Windows、macOS、Linux 电脑成为局域网媒体投屏接收端的**原生 Go 实现**（本仓库唯一主项目）。

## 特性

- **单一原生二进制**：无 Python/CherryPy/lxml 依赖，`CGO_ENABLED=0` 五端交叉编译（macOS arm64/amd64、Windows amd64、Linux amd64/arm64）。
- **DLNA/UPnP**：SSDP 组播发现 + SOAP 控制 + GENA 事件回调。
- **MPV 渲染器**：JSON IPC 双向同步，延迟挂载外挂音轨/字幕，Windows NVIDIA RTX VSR/HDR。
- **AirPlay（UxPlay 伴随）**：独立 MAC、固定避让端口、`-hls`/`-nofreeze` 自动降级、macOS 关窗与切网自动重置。
- **B 站 NVA 弹幕投屏**：二进制长连接帧、XML→ASS 弹幕、DASH 1080P+ 分轨。
- **内嵌 Web 设置台（`/`）与手机遥控（`/remote`）**：`go:embed`，Loopback + CSRF / PIN 鉴权。

## 目录结构

```
.
├── go.mod                    # Go 模块（module castdeck）
├── cmd/castdeck/               # CLI 入口
├── internal/                 # 核心包（仅标准库）
│   ├── config/ state/ ssdp/ protocol/ renderer/ airplay/ nva/ server/
├── plugins/                  # 插件源（插件商店从这里下载，必须留在根目录）
├── scripts/build_go.sh       # 五端交叉编译 + macOS .app 打包
└── .github/workflows/test.yml
```

## 构建与运行

```bash
# 本机运行（DLNA + AirPlay + NVA 全开）
go run ./cmd/castdeck -airplay -nva

# 仅 DLNA（默认）
go run ./cmd/castdeck

# 交叉编译全部平台 + macOS .app
bash scripts/build_go.sh dist/go

# 测试
go vet ./...
go test -race ./...
```

CLI 参数：`-port`、`-name`、`-config`、`-mpv`、`-airplay`、`-nva`、`-dry-run`、`-version`。

> 依赖：需要本机装有 `mpv`（DLNA 播放）与 `uxplay`（AirPlay，可选）。配置文件位于 `~/Library/Application Support/CastDeck/castdeck_setting.json`（macOS）。

## 许可

GPL-3.0-or-later。详见 [LICENSE](LICENSE) 与 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
