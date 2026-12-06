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

## 发布与 APNs 注意事项

- 推送 `v*` 标签生成 Release 草稿；点 **Publish release** 后才触发 TestFlight 公开测试发布（配置见 [.github/workflows/package.yml](../.github/workflows/package.yml) 与 [.github/workflows/testflight-release.yml](../.github/workflows/testflight-release.yml)）。
- 若同版本已有构建在 Apple 审核中，需等审核结束后重跑发布任务；公开测试获批后重跑公开分发任务更新 `update-ios.json`。
- 正式签名 Android APK 与调试签名包不可覆盖安装，首次切换需卸载重装。
- APNs 发送端配置：`go run ./scripts/apns setup -team XNDA84PBM3 -environment <sandbox|production> /path/to/AuthKey_KEYID.p8`（可用 `go run ./scripts/apns status` 核验）。
