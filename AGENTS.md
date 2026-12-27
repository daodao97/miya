# Miya

- 用户授权安装时，按 [安装与后台服务升级](docs/install-and-upgrade.md) 构建、验签、替换、重开窗口并核验；不要用 `pkill`/`killall`/`kill -9` 强杀 `Miya -server` 或删除 `service.sock`/`service.lock`，忙碌旧后台由 `connectService` 空闲后自动切换。
- NSGo 是唯一界面入口（`go build ./...`、`go test ./...`，无需迁移标签）；打包用 `scripts/build-macos.sh` / `build-ios.sh` / `build-android.sh`（配置在 `nsgo.yaml`），见 [NSGo 打包](docs/nsgo-packaging.md) 与 [迁移记录](docs/nsgo-migration.md)。共享 Go cache，不跑全仓库 race。
- 设计取舍见 [docs/domain-decisions.md](docs/domain-decisions.md)；双端 UI 规范见 [docs/ui-design-guidelines.md](docs/ui-design-guidelines.md)。
