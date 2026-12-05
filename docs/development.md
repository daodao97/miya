# 开发指南

从源码构建、测试与隔离运行。使用说明见 [README](../README.md)。

## 准备

需要 Git、[go.mod](../go.mod) 指定的 Go 工具链以及 Python 3。`go.mod` 已固定 MyGo fork 版本，普通构建会自动下载依赖，无需克隆 `../mygo`。

```sh
git clone https://github.com/daodao97/miya.git
cd miya
go mod download
```

## 构建

- **macOS**：`./scripts/build-macos.sh`（输出 `build/darwin-<arch>/Miya.app`，可加 `-platform darwin/arm64`）。安装或覆盖 `/Applications/Miya.app` 使用 `./scripts/install-macos.py`，见 [安装与后台服务升级](install-and-upgrade.md)。
- **Windows / Linux 桌面端**：`go tool mygo build -platform windows/amd64` 或 `linux/amd64`（支持 `arm64`）。
- **iOS**：模拟器 `MIYA_IOS_PLATFORM=ios/simulator ./scripts/build-ios.sh`；真机配置 Apple Team / 证书 / provisioning profile 后运行 `./scripts/build-ios.sh`。
- **Android**：需 JDK 17、Android SDK/NDK 与 `ANDROID_HOME`（NDK 版本见 [.github/workflows/package.yml](../.github/workflows/package.yml)），运行 `./scripts/build-android.sh`（加 `--install` 安装到已连接设备）。
- **Linux 服务端**：`./scripts/build-server.sh amd64`（或 `arm64`），部署见 [服务器文档](server.md)。

## 测试与隔离运行

```sh
go vet ./...
go tool mygo i18n check
go test ./...
```

macOS 上用隔离实例验证界面和后台，不覆盖已安装应用：

```sh
./scripts/run-isolated.sh        # 构建并启动（status 查看状态，stop 退出后台）
```

隔离实例使用独立的 Miya 数据目录（默认 `~/Library/Application Support/Miya-dev`），但仍共享 `~/.codex` 和 `~/.claude`；不要在正式版和隔离版中同时打开同一会话。

## 发布与 TestFlight 注意事项

各平台打包与发布配置见 [.github/workflows/package.yml](../.github/workflows/package.yml) 和 [.github/workflows/testflight-release.yml](../.github/workflows/testflight-release.yml)。

- 推送 `v*` 标签生成 Release 草稿；点 **Publish release** 后才触发 TestFlight 公开测试发布。
- 若同版本已有构建在 Apple 审核中，新构建上传后需等审核结束再重跑失败的发布任务；公开测试获批后，重跑公开分发任务以更新 `miya-testflight` 的 `update-ios.json`。
- 正式签名的 Android APK 与调试签名包不可直接覆盖安装，首次切换需卸载重装。
