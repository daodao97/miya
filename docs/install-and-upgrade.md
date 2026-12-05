# 安装与后台服务升级

## 进程分离与升级策略

- `Miya`（窗口）、`Miya -server`（后台服务）、`Miya -mcp`（MCP 工具进程）独立运行。替换应用包只更新磁盘文件，不代表运行中的后台已升级。
- 新窗口启动时通过 `service/client.Connect` 比较 `hello` 中的 `version`、`exe`、`exeTime`：旧后台空闲时自动重启切换；旧后台忙碌时发送 `quitWhenIdle`，保持运行中任务不中断，空闲后退出并由窗口自动重连新版。
- 不要使用 `pkill Miya`、`killall Miya`、强杀 `-server` 或删除 socket/lock 文件；当前执行安装的对话本身可能由旧后台承载，等待它空闲才返回会死锁。
- 支持后台服务的平台连接失败时不回退为本地独立 Agent，避免双写者争用会话（独立调试需显式设置 `MIYA_SERVICE=0` 或使用 `scripts/run-isolated.sh`）。

## macOS 本地安装

用户已授权安装时直接执行：

```sh
./scripts/install-macos.py
```

脚本依次执行：

1. `./scripts/build-macos.sh -platform darwin/<arch>`（`CGO_ENABLED=0`）并严格验签；若 designated requirement 变更会发出 TCC 重授权警告。
2. 调用 `./scripts/service-status.py` 记录安装前后台状态（仅输出版本、PID、忙碌项目与计数，不转储对话/草稿/配置）。
3. 复制到 `/Applications/.Miya-install-*` 验签，再原子重命名旧版为 `.Miya-backup-*` 并切入新版，校验二进制 SHA-256。保留备份用于回滚。
4. 按进程 ID 请求旧桌面窗口正常退出，确认退出后在后台打开新版，再次运行 `./scripts/service-status.py` 核验。若旧窗口正在前台，或未在退出请求后关闭，脚本会保留该窗口并报告重开延期。

验收报告须分别说明三项实际状态：已安装二进制（验签与 SHA-256）、新窗口进程是否已运行、后台 `hello` 是否已切到新版（若旧后台仍忙碌，如实说明延期生效）。

## 独立验证与签名

- 隔离运行不覆盖已安装应用：`scripts/run-isolated.sh`（状态 `status` / 停止 `stop`）。隔离目录独立于正式数据，但共享 `~/.codex` 与 `~/.claude`，不要在两个实例中同时打开同一会话。
- 正式签名使用 Team ID `XNDA84PBM3` 的 Developer ID Application（bundle ID `com.daodao.miya`），本机证书 SHA-1 放在未跟踪的 `.mygo/macos-signing-identity`。切换签名身份或续期证书时需核对 designated requirement，必要时重新授予屏幕录制/辅助功能权限。
- 远程工作空间升级通过官方 GitHub Release 的 `miya-update.json` 发布（仅接受严格更高版本，不自动降级）。
