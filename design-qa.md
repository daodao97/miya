# Miya 配对电脑与连接权限验收

图 3 的双栏管理面板已通过原生 MyGo 离屏界面检查。检查覆盖浅色、深色、简体中文、英文、长名称和键盘操作。下方截图使用临时测试数据，未读取、展示或重置真实设备的连接码。当前没有未解决的 P0、P1 或 P2 问题。

## 参考图与实际界面

[图 3 原图](build/_workspace-ui/option-3.png) 为 1627 × 967 像素，未提供原始设备倍率。测试窗口为 1180 × 820 逻辑点，使用 2 倍渲染，截取中心 630 × 375 逻辑点，输出 1260 × 750 像素。面板宽 540 点、高 306 点，顶部工具栏高 47 点，左侧设备列表宽 183 点，行高 34 点。原生界面没有 CSS 视口。

- [整体并排对照](build/_workspace-ui/computers-comparison.png) 和[详情局部对照](build/_workspace-ui/computer-details-comparison.png) 左侧是参考图，右侧是实图。两边均选中 mbp-home，显示三项状态、改名、移除和检查连接。左右分栏位置、标题层级与底部按钮对应。
- [浅色管理面板](build/_workspace-ui/computers-light.png)和[深色管理面板](build/_workspace-ui/computers-dark.png)保留蓝色选中背景和带文字的就绪状态。使用系统字体、主题色和 Tabler 图标。图标描边及背景内容随原生组件和当前窗口变化，连接状态来自选中的配对记录。
- [新建连接](build/_workspace-ui/sharing-new-light.png)、[仅共享 Agent](build/_workspace-ui/sharing-agent-dark.png)和[允许远程工作区](build/_workspace-ui/sharing-workspace-light.png)使用 1080 × 810 逻辑点窗口。连接权限切换只改变当前查看的码，不启动另一种共享。只有工作区页展示手机二维码。
- [手机浅色](build/_workspace-ui/pairing-mobile-light.png)与[手机深色](build/_workspace-ui/pairing-mobile-dark.png)使用 390 × 844 逻辑点，上下预留 59 和 34 点安全区。手机遇到 Agent 码会提示改用工作区连接码。

## 发现与修复

- **P1，已修复**。旧版完整连接码可打开工作空间。新增独立身份后，Agent 码只连接 Agent 服务。即使省略地址中的权限提示，也无法读取工作空间状态。两种码同时存在时，剪贴板测试验证了各自的复制内容。
- **P1，已修复**。设备管理和选取工作空间已分开。新窗口开始管理后，另一窗口的旧表单会关闭。检查结果不会覆盖后来选中的电脑。工作空间菜单、命令面板和 MCP 的远程工作列表均隐藏仅共享 Agent 的条目。
- **P2，已修复**。英文管理入口原先被截断。菜单宽度由 206 点调整到 232 点，状态标签按译文宽度对齐。[英文菜单](build/_workspace-ui/desktop-workspace-menu.png)与[英文面板](build/_workspace-ui/computer-english-light.png)可见完整文案。[长设备名](build/_workspace-ui/computer-long-dark.png)省略尾部并保留铅笔按钮。
- **P2，已修复**。手机端拒收 Agent 码后未展示错误。配对页现独立订阅错误和扫码状态，配对指引已改为「设置 → 连接」。

## 交互与权限

- [x] [工作空间菜单](build/_workspace-ui/workspace-light.png)可直接切换完整工作空间。上下键、End、Esc、长列表滚动和取消连接保持有效。
- [x] [添加](build/_workspace-ui/computer-add-light.png)和[改名](build/_workspace-ui/computer-rename-dark.png)不会切换工作空间。重复配对保留原别名，改名同步至主窗口、独立窗口和 Agent 选择器。
- [x] [移除确认](build/_workspace-ui/computer-remove-dark.png)写明仅清除本机配对。活动窗口、未完成的任务和未保存的工作受到保护。连接检查能区分空列表、旧后台、无法连接与[仅共享 Agent](build/_workspace-ui/computer-agent-light.png)。
- [x] 本地 Tailcat 中继验证两种授权、断线、重启和独立重置。Codex、Claude Code 和 Pi 使用真实 CLI、临时项目和本地模拟模型验证了文件读取、写入、命令执行和拒绝编辑。没有使用生产模型或实际设备上的配对记录。

截图可在仓库根目录通过以下命令重建。

```sh
MIYA_SNAPSHOT="$PWD/build/_workspace-ui" go test ./internal/ui ./tests/integration -run 'TestSharingScopeSnapshot|TestDesktopWorkspaceMenuSnapshot|TestDesktopComputerMobilePairingScreen|TestDesktopWorkspaceSidebarFlow' -count=1
```

final result: passed
