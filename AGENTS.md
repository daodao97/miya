# Miya

- 用户授权安装后直接执行 `./scripts/install-macos.py`（不要停在建议或重复确认），验收按脚本输出的 `Verification summary` 如实报告。
- 不要用 `pkill`、`killall`、`kill -9` 强杀 `Miya -server` 或删除 `service.sock`/`service.lock`；忙碌的旧后台通过 `connectService` 在空闲后自动切换，不要阻塞等待当前对话结束。
- 不可由测试强制的设计取舍见 [docs/domain-decisions.md](docs/domain-decisions.md)。
- 桌面端与移动端 UI 改动遵循 [docs/ui-design-guidelines.md](docs/ui-design-guidelines.md)（含 `MIYA_SNAPSHOT` 双主题截图自检）。
