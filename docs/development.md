# 开发与发布运维

## 构建与测试

```sh
go vet ./...
go tool mygo i18n check
go test ./...
```

- **macOS**：`./scripts/build-macos.sh`；授权安装用 `./scripts/install-macos.py`；隔离验证用 `./scripts/run-isolated.sh`（独立 Miya 数据目录 `~/Library/Application Support/Miya-dev`，但共享 `~/.codex` 与 `~/.claude`，不要在正式版和隔离版同时打开同一会话）。
- **iOS / Android / Linux 服务端**：`./scripts/build-ios.sh`、`./scripts/build-android.sh`、`./scripts/build-server.sh <amd64|arm64>`。
- **macOS 签名**：正式签名使用 Team ID `XNDA84PBM3`（bundle ID `com.daodao.miya`），本机证书 SHA-1 放在未跟踪的 `.mygo/macos-signing-identity`；切换证书时需核对 designated requirement，必要时重授 TCC 权限。

### 跨设备 Agent 联调

项目端保管对话和项目目录，每轮通过独立配对连接发送消息并处理工具请求。运行端按所选账号启动临时 CLI。Codex 使用隔离的动态工具，Claude Code 使用独立 MCP 配置，Pi 加载项目扩展。三者共用 `internal/mcp/workspace` 的工具定义和项目端审批流程。

「仅共享 Agent」使用独立的 Tailcat 身份，只有服务端口。接入时，后台先绑定 Agent 授权，再处理请求，只允许 Agent 握手、读取可用 Agent、发起一轮对话和回复项目端工具请求。URL 的 `scope=agent` 用于接收端界面提示。授权取决于连接的服务端身份，移除 URL 标记不会增加权限。独立码不发布到 iCloud，也不会覆盖 `miya -connection` 使用的工作区连接文件。

`go test ./internal/service/server ./internal/phone/server -run 'TestScopedPairing|TestAgentSharingLifecycle|TestStoppedAgent'` 使用本地中继检查两种授权、断开和重置。管理面板和连接设置的双主题截图可通过 `MIYA_SNAPSHOT="$PWD/build/pairing" go test ./internal/ui ./tests/integration -run 'TestSharingScopeSnapshot|TestDesktopWorkspaceMenuSnapshot' -count=1` 生成。

安装三个 CLI 后，可额外运行以下联调。测试使用临时用户目录、本地 Tailcat 中继和本地模拟模型服务，检查工具列表、文件读写、命令结果和拒绝审批。双机网络环境及真实模型需另行验证。

```sh
MIYA_PAIRED_CLI_TEST=1 go test -race ./internal/controller -run '^TestNativePairedTools$' -count=1
```

### iOS 通知图标

[iOS 会在普通通知中显示应用图标](https://developer.apple.com/design/human-interface-guidelines/notifications/)。更换 `resources/icon.png` 后，运行 `go run ./scripts/ios-icon` 生成 `resources/ios/app-icon.png`，再用 `./scripts/build-ios.sh` 构建。

验证升级时，先让旧版收到一条通知，再覆盖安装新版并发送一条新通知。如果主屏幕图标已更新，新通知仍显示旧图标，按 [Apple 工程师的建议](https://developer.apple.com/forums/thread/775787)重启 iPhone，解锁后再用一条新通知复测。

## 远程桌面验证

Mac 整屏会话使用 ScreenCaptureKit 持续采集，按接收端能力选择 HEVC、H.264 或 JPEG。iOS 和 macOS 可使用 VideoToolbox，Android 和旧版客户端使用 JPEG。单窗口采集始终校验窗口 ID 和进程 ID。省流量模式限制视频长边为 1280 像素，最高 20 帧/秒，视频目标码率为 2.5 Mbps。JPEG 的流量随画面细节变化。

默认通过配对连接上的 WebSocket 传输。实验性 WebRTC 需要在 **Mac 后台进程** 的环境中设置 `MIYA_DESKTOP_WEBRTC=1`，并由新版手机通过局域网 IPv4 直连。协商和输入仍走原有加密连接，压缩帧使用 Pion 的有序 DataChannel。双方只使用配对连接的地址及临时 UDP 端口，无外部 STUN 或 TURN 服务。协商失败时回到 WebSocket。虚拟屏使用非公开的 CoreGraphics 接口，仅在运行时接口检查通过后显示创建入口。

```sh
go test -race ./internal/desktop/... ./internal/desktopcontrol ./internal/desktopvideo ./internal/desktoprtc
go test ./internal/mobile ./internal/ui ./tests/integration -run 'Desktop|Takeover|RemoteControl'
MIYA_VIDEO_TEST=1 go test ./internal/desktopvideo -count=1 -bench VideoToolbox1080p -benchtime=180x
MIYA_DESKTOP_STREAM_METRICS=1 go test ./internal/desktop/control -run 'TestDesktopStreamTransportMetrics|TestFixedStreamMetrics' -count=1 -v
```

前两项验证协议与交互。第三项测合成画面的编解码。第四项分别测预编码 JPEG 传输和 1080p HEVC 编码、传输、解码全程。HEVC 测试使用固定的 60 Hz 合成画面，预热 30 帧后统计 300 帧，分别验证 WebSocket 和 WebRTC 实际协商结果。

以下可选测试需在具备录屏权限且已解锁的 Mac 上运行。它们读取当前屏幕，在本机内存中完成采集、编码和解码，不保存画面或发送系统输入。

```sh
MIYA_DESKTOP_CAPTURE_PROBE=1 go test ./internal/desktop ./internal/desktop/control -run 'TestNativeDesktopStream|TestLiveStreamMetrics' -p 1 -count=1 -v
```

虚拟屏测试会短暂更改系统显示器布局，可能移动窗口。仅在获得使用者同意后运行。它通过本机加密连接创建并选择 800×1732 点的扩展屏，验证首帧的 2 倍缩放、1600×3464 解码尺寸及撤销后原显示器集合和主屏的恢复。

```sh
MIYA_DESKTOP_VIRTUAL_PROBE=1 go test ./internal/desktop/control -run '^TestLiveVirtualDisplay$' -count=1 -v
```

真机联调可为 Mac 后台进程设置 `MIYA_DESKTOP_STREAM_METRICS=1`。画面更新时每隔约 5 秒输出本机发送帧率、有效载荷带宽、采集与编码合计耗时 P95、写入耗时 P95，以及手机最近上报的解码和位图更新平均耗时。写入耗时不代表网络往返，位图更新不表示屏幕已显示。关闭变量即可停止记录。

静止时没有持续的视频帧。评估时分别记录首帧时间、画面运动期间的更新频率、帧间隔 P95 和带宽。本机回环结果不包含真实 Wi-Fi 和手机渲染。真机验收还应检查切换网络、切回前台、锁屏后恢复、显示器断开、授权窗口关闭，以及结束会话后临时屏的移除。

## 发布与 APNs 注意事项

- 推送 `v*` 标签后会自动正式发布 GitHub Release，并在发布完成后直接派发 `main` 分支的 TestFlight 公开测试构建；若手动在 GitHub 发布草稿 Release，仍会由 [.github/workflows/testflight-release.yml](../.github/workflows/testflight-release.yml) 触发 TestFlight（主构建配置见 [.github/workflows/package.yml](../.github/workflows/package.yml)）。
- macOS 应用内更新共用 `miya-<版本>-darwin-universal.tar.gz`。MyGo 的 `signature2` 包含目标架构，`update-darwin-{universal,arm64,amd64}.json` 必须分别签名。用与发布版本一致的 `mygo.json` 执行 `go run ./scripts/macos-feeds <发布文件目录>` 可离线验签。
- 已发布版本需要补签时，在 `main` 手动运行 [Re-sign macOS update feeds](../.github/workflows/macos-feeds.yml)。工作流校验当前 `mygo.json` 版本的原始通用包和清单，只生成两份架构清单供复核。验签通过后仅替换对应 Release 中的 `update-darwin-arm64.json` 和 `update-darwin-amd64.json`。远程工作区使用独立的 `miya-update-*.json`。
- 若同版本已有构建在 Apple 审核中，需等审核结束后重跑发布任务；公开测试获批后重跑公开分发任务更新 `update-ios.json`。
- 正式签名 Android APK 与调试签名包不可覆盖安装，首次切换需卸载重装。
- APNs 发送端配置：`go run ./scripts/apns setup -team XNDA84PBM3 -environment <sandbox|production> /path/to/AuthKey_KEYID.p8`（可用 `go run ./scripts/apns status` 核验）。
