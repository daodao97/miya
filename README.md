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


## 文档

- [开发与发布运维](docs/development.md)
- [Linux 服务器](docs/server.md)
- [设计取舍](docs/domain-decisions.md)
- [Agent Profile 设计](docs/agent-profile-design.md)
