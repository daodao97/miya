<div align="center">

<img src="assets/app-icon/icon.png" width="96" alt="Miya" />

# Miya

简单克制, 刚好够用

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

## 手机远程桌面

打开远程桌面后，点底部的「…」可切换「自动」和「省流量」。自动模式优先使用设备支持的硬件视频编码，停止滚动后补一张清晰截图。省流量模式降低分辨率和帧率。触控板模式下，手机在本地绘制鼠标指针。授权弹窗仍限定在指定窗口内。

在支持的 Mac 上，可从桌面列表选择「新建手机专属桌面」，按手机画面比例创建一个扩展显示器。该功能处于实验阶段，可能影响窗口排列。结束远程控制或连接断开时，临时显示器会移除。

## Bot 消息与群聊

在桌面侧栏或手机抽屉点选助手或群聊，直接进入气泡对话。输入框旁的 `@` 可以选择助手。群成员的署名旁有箭头时，点击署名可查看对应的执行会话。项目和委派执行会话保留原有开发界面。

**Bots → 消息** 可以查看最近对话、未读结果和等待回复的会话。在 **新建 Bot** 中选择「群聊」并勾选已有助手，或选择「研发团队」「写作团队」一次创建群助手和两名成员。群设置里可以调整成员；删除群聊不会删除独立助手。

在群里输入 `@`，按名称或职责选择一名或多名助手。例如，选择审查员后输入「检查 Miya 项目的本次变更，只读检查，不修改文件」。协调助手通过 Miya MCP 分派任务，成员在独立会话中执行，回复带署名返回原群。未指定项目的成员讨论使用只读权限；项目任务受协调助手和成员的权限限制。角色委派引用成员的职责摘要与执行配置，不复制其私聊或记忆文件。

**Bots → 事项** 汇总待处理、进行中、失败或停止、已完成的工作。展开事项可回到原对话或执行会话，查看结果后可验收或撤销验收。人工验收不改变执行结论，也不会自动发布。

## 本机扩展

在桌面端「设置 → 扩展」中，按列为 Codex、Claude Code、Pi 和 Antigravity（agy）分别启用或停用 MCP 服务和技能。Cua Driver 默认列在 MCP 服务首行，安装后刷新即可启用。MCP 和技能的开关相互独立。

可以按名称、插件或智能体搜索。除用户级配置和共享技能外，列表还会读取 Claude Code 已登记的插件和本地项目 MCP、Codex 插件缓存和系统技能、Pi 配置的技能目录和软件包、Antigravity 插件和内置技能，以及 LocalMCP、Cursor 和 Claude Desktop 的本机配置。标为「已缓存」表示本机有文件，启用状态未确认。Miya 不扫描插件市场、各个项目的工作目录或使用独立配置目录的自定义档案。

来源列显示文字的扩展由原智能体管理。勾选其他智能体时，Miya 会复制技能目录或可移植的 MCP 连接配置，保留来源文件。插件自带的工具、登录状态和运行依赖需单独配置。复制项目扩展前会要求确认。同名服务配置不一致时不会自动选择。

更改会写入本机 CLI 的用户级配置，终端启动的同一智能体也会读取它。已在运行的智能体需重启。

为新智能体启用已有 MCP 服务时，连接配置中的凭据也会复制到目标配置。停用技能会保留文件。首次单独停用共享技能时，Miya 会先请你确认是否将它移出 `~/.agents/skills`，这可能影响列表外的应用。

点击扩展行末的废纸篓，选择要删除的安装位置并确认。可以同时选择多份，包括已停用的副本。删除 MCP 会清除所选连接配置及其中的凭据，保留服务程序。技能目录会移到系统废纸篓，删除符号链接会保留其指向的文件。删除共享目录里的技能会影响使用该目录的所有应用。内置、插件、项目和自定义目录中的来源由原应用管理，已复制到其他智能体的副本可单独删除。

## 文档

- [原生 Intelligent UI（OpenUI Lang）](docs/intelligent-ui.md)
- [Agent 生成的交互页面](docs/agent-ui.md)
- [开发与发布运维](docs/development.md)
- [安装与后台服务升级](docs/install-and-upgrade.md)
- [Linux 服务器](docs/server.md)
- [设计取舍](docs/domain-decisions.md)
- [UI 设计规范](docs/ui-design-guidelines.md)
- [Agent Profile 设计](docs/agent-profile-design.md)
- [NSGo 迁移记录](docs/nsgo-migration.md)
- [NSGo 打包说明](docs/nsgo-packaging.md)
- [NSGo 打包验收记录](docs/nsgo-packaging-verification.md)
- [NSGo 手机核心](docs/nsgo-mobile-core.md)
- [NSGo 手机推送](docs/nsgo-mobile-push.md)
- [NSGo 测试迁移](docs/nsgo-test-migration.md)
- [Mira 功能调研与 Miya 设计建议](docs/mira-analysis.md)
- [Alma 与 Miya 对照研究](docs/alma-analysis.md)
