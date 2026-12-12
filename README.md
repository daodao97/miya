<div align="center">

<img src="assets/app-icon/icon.png" width="96" alt="Miya" />

# Miya

简单克制, 刚好够用的 Agent GUI

[![Package](https://github.com/daodao97/miya/actions/workflows/package.yml/badge.svg)](https://github.com/daodao97/miya/actions/workflows/package.yml)
![Platforms](https://img.shields.io/badge/platform-macOS%20·%20Windows%20·%20Linux%20server%20·%20iOS%20·%20Android-6c5ce7)

<img src="assets/readme/hero.png" alt="Miya 的桌面主窗口和手机端" />

</div>

## 简介

Miya 在同一窗口与后台服务中管理 Codex、Claude Code、Pi 与 Antigravity 会话，支持独立后台常驻、端到端加密手机端配对、远程桌面、Agent 协作、共享记忆、自动化与动作审查。

## 使用

1. 在运行任务的电脑上安装并登录所需 Agent CLI。
2. 从 [Releases](https://github.com/daodao97/miya/releases) 下载桌面版，或通过 [TestFlight](https://testflight.apple.com/join/8uEWJnDZ) 安装 iOS 端并在「设置 → 手机」扫码配对。
3. 部署远程服务端见 [Linux 服务器文档](docs/server.md)。

系统要求：macOS 13+（远程桌面需 14+），iOS 17+。连接码等同对应工作空间操作权限，仅提供给可信设备。

## 本机扩展

在桌面端「设置 → 扩展」中，按列为 Codex、Claude Code、Pi 和 Antigravity（agy）分别启用或停用 MCP 服务和技能。Cua Driver 默认列在 MCP 服务首行，安装后刷新即可启用。MCP 和技能的开关相互独立。

更改会写入本机 CLI 的用户级配置，终端启动的同一智能体也会读取它。已在运行的智能体需重启。项目配置、插件和使用独立配置目录的自定义档案不在此页管理。

为新智能体启用已有 MCP 服务时，连接配置中的凭据也会复制到目标配置。停用技能会保留文件。首次单独停用共享技能时，Miya 会先请你确认是否将它移出 `~/.agents/skills`，这可能影响列表外的应用。

## 文档

- [开发与发布运维](docs/development.md)
- [Linux 服务器](docs/server.md)
- [设计取舍](docs/domain-decisions.md)
- [Agent Profile 设计](docs/agent-profile-design.md)
