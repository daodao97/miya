# Alma 与 Miya 对照研究

2026-12-27 · [Alma `6d050127`](https://github.com/yetone/alma/tree/6d050127281b0bde1061bb886db328da3fe68548) · [Miya `c175d7d8`](https://github.com/daodao97/miya/tree/c175d7d8dacd57d4158bdf7b2230e374285a1906)

**建议把 Miya 的下一步放在「事项」上。** 用户离开电脑以后，能在一处看清谁在等他、当场回答、知道哪个版本通过了什么检查，最后决定是否验收。Alma 最有价值的启发是让已经在运行的工作随时能被接入、追踪和干预。Miya 已经有跨端审批、委派尝试链、自动化报告与人工验收，补齐它们之间的连接就能先兑现大部分价值。

工程上有两件事值得先做。**手机收到发送失败回执后，另一来源的同文消息会让重试入口消失**。此外，**Git 变更列表切换文件时会重建所有行**。两项都在固定版本的 Miya 副本中做了对照实验，复现条件和边界见第 6 节。

本文区分官方说明、代码行为、隔离实验与设计建议。对照以两个提交为准，Miya 先前未提交的本地改动不在样本中。本文没有改变产品行为，也未验证发行包、云端、真实账号或真机网络。

## 1. 两种使用习惯，决定了两套架构

假设你在电脑上交代「修复导出中文乱码，交一个 Excel 能打开的例子」，三个 Agent 正在工作，随后你只带着手机出门。

| 你遇到的情况 | Alma 可以怎么做 | Miya 已经能做什么 | 还值得补什么 |
| --- | --- | --- | --- |
| 修复已经在终端里跑了 | 连接受支持的 herdr 面板，在对话和真实终端间切换 | 按 CLI 协议操作会话，发现或恢复部分原生历史，另有项目终端 | 让外部运行中的会话先只读可见，标明谁持有控制权 |
| 一个 Agent 要你选编码，另一个等批准执行命令 | Lead 的子任务详情把问题、审批、终端选项收在一起 | 有等待分组、跨对话弹层和手机审批，普通等待行点开会跳到会话 | 在事项里直接答有可靠身份的问题，保持当前位置 |
| 原本随口说的一件事需要跟到底 | 看板可把已存在的 Agent 会话收成卡，继续追踪 | 委派和自动化有事项，普通会话也能显示等待、状态卡与未读结果 | 从某一条原始请求显式加入事项，不重跑 |
| Agent 说已完成，PR 已经多推了一次 | Lead 跟踪 PR 和 CI，看板把停工与验收分开 | 有尝试链、结果来源、文件入口、自动化检查和人工验收 | 检查绑定提交或文件版本，新版本不能继承旧结论 |
| 上周和今天都做了同样的检查 | 对话结束后根据可识别的操作提示提炼流程 | 有会话引用快照、自然语言自动化草稿、试跑和复查 | 验收后从选中的输入、产物、检查创建草稿 |

这条路径是设计推演。Alma 的 herdr、Lead、看板和自有对话各有入口，表中没有假定它们是一个默认启用的连续流程。以下逐项给出依据。

### 运行中的会话归谁管理

**Alma 有两条路线。** 一条由 Alma 负责调用模型、组织工具和处理流式回复。它为[多家模型供应商移植了部分 SDK](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/ai/USAGE.md#L1-L30)，还需要处理 [Go 与 Node 之间的模型选择和回退](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/turns/aimodel.go#L1-L13)。另一条是作为 herdr 的图形客户端，通过 [CoreSource](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/herdr/coresource.go#L21-L34) 取得终端、机器和会话信息，用 [CoreStatus](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/herdr/corestatus.go#L14-L28) 综合运行时上报、会话记录和屏幕线索。对于能够解析的 CLI，用户会看到结构化对话，其余可以退到终端。在支持的环境中，对话视图和终端视图指向同一次执行。[官方说明](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/zh/features/herdr.md)还描述了 Herdr Core 与 TUI 的迁移、忙碌会话暂留原处，以及通过 SSH 接另一台机器的限制。这里有明确的运行环境前提，不能据此推导出可以无损接管任意终端。

**Miya 的核心是原生协议适配。** [统一接口](../internal/agent/adapter.go)背后分别处理 [Codex app-server](../internal/agent/codex/session.go)、[Claude Code stream-json](../internal/agent/claude/native/client.go)、[Pi RPC](../internal/agent/pi/native/client.go) 和 [Antigravity ACP](../internal/agent/antigravity/session.go)。好处是可以按真实协议区分提问、批准、恢复、停止和执行结果。已有 [Pi 发现](../internal/agent/pi/discover.go)、[Claude 历史](../internal/agent/claude/history.go)、[其他进程持有的会话](../internal/controller/remote_host.go#L757-L814)和[项目终端](../internal/controller/remote_terminal_unix.go)。读到记录、向既有进程发输入、独占恢复会话，是三种不同能力。

**取舍。** 优先保留原生路径。如果用户经常从终端开工，可以只为一种已有来源做实验。在用户指定的工作区显示运行中、可能在等人或状态未知，同时标明来自协议、记录还是推断。第一版只开放查看、定位原处和显式另开分支。只有能验证控制权转移时才提供接管。屏幕文字可以提示用户去看，不能据此生成有执行力的批准按钮。可以跟踪找回原会话的成功率、误报等待率和双重写入次数。

### 工程成本差在哪里

| 维度 | Alma | Miya | 对 Miya 的含义 |
| --- | --- | --- | --- |
| 客户端 | [桌面 Go + Mygo，iOS SwiftUI，Android Compose](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/README.md)，桌面带定制 Mygo | [Go 依赖](../go.mod)与[共享组件](../internal/widgets/bot_inbox.go)，桌面、手机共用大量呈现逻辑 | 可以借同类 UI 的性能经验。具体 API、布局引擎与生命周期需在 Miya 版本上验证 |
| 后台 | [Go 服务按需启动 Node](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/server/lazy.go#L36-L65)，部分配置启动时即需要 Node。[Lead](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/server/g159_leadgo.go)、[Legion](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/server/g160_legiongo.go) 和 [Board](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/server/g162_boardgo.go) 都有 Go 路由 | [独立 Go 服务](../internal/controller/service_bootstrap.go)负责共享状态和 Agent 生命周期，[Linux 服务](server.md)可单独部署 | 复用现有服务作为状态权威。Alma 的双栈兼容和迁移成本没有必要引入 |
| 远程 | [手机与多主机](https://alma.now/docs/zh/guide/mobile)、[服务部署](https://alma.now/docs/zh/guide/server)、herdr 机器连接是不同路径 | [手机配对、专属桌面、跨端工作](../README.md)和[会话重连](../internal/controller/phone_resume.go)已存在，桌面控制有宿主平台限制 | 最值得补的是每条任务的执行机器、可用动作和断线后状态。远程桌面适合兜底 |
| 账号和常驻 | [官方说明](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/zh/features/herdr.md)把账户、剩余额度的更新时间、工作时防休眠放在使用现场 | 已有 [Profile](../internal/agent/profile/profile.go)、[额度与轮换](../internal/ui/desktop_usage_rotation.go)和[服务防休眠](../internal/service/server/keepawake.go) | 在决定「换谁继续」时显示实际账号、额度时间与限制，沿用已有设置 |
| 协作边界 | [Team](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/zh/features/team.md)供不同人邀请入频道，另有 Agent 分工 | [Bot 群聊](../README.md)组织助手，委派权限受来源和成员约束 | 真人协作牵涉成员身份、可见范围、费用和撤销，不能等同于多加一种 Bot |

## 2. 最值得做的产品改动，在「事项」当场回答

Alma 的 [Lead](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/docs/lead.md) 保存指向各执行会话的引用。它把问题带回调度者所在的界面，回答仍属于用户。[Ask 结构](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/lead/ask.go#L1-L63)区分问题、工具审批与屏幕选项，携带实际命令、选项和危险提示。[提交处理](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/lead/ask.go#L304-L365)重新读取当前问题，身份变化就返回冲突。[桌面详情](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/desktop-native/internal/app/lead_detail.go)也处理了答完后旧轮询结果又到达的情况。这三个环节比添加一列「待处理」更重要。

Miya 已有[跨项目活动分组](../internal/chat/presentation/sidebar_activity.go)、[等待原因](../internal/controller/statecards.go)、[审批说明](../internal/appmodel/approval_view.go)和[跨会话弹层测试](../tests/integration/approval_source_test.go)。[事项组件](../internal/widgets/bot_inbox.go#L490-L581)会按目标去重，普通等待行点击后打开会话。当前「等你回答」里还可能有缺报告和待验收。它们需要的动作差异很大。

| 条目实际代表什么 | 首屏要看见什么 | 合适的操作 |
| --- | --- | --- |
| 有结构化 ID 的问题 | 项目、执行者、问题和选项 | 原处作答，切换设备后看到最新状态 |
| 正在请求授权 | 命令、目录、原因、权限范围 | 复用原生审批控件。详情不足就打开原处，不从通知直接授权 |
| 状态卡说在等人 | 引用的原文、时间、是否已过期 | 打开会话或起草回复，不把模型描述变成可执行授权 |
| 已结束却未交报告 | 哪一次尝试、缺什么、是否还有上一版结果 | 补交报告或查看上次结果，保留来源 |
| 有结果待验收 | 交付物、版本、验证方式、时间 | 验收、继续改或稍后复查 |

**最小实现建议。** 从有可靠身份的单选问题做起。比如「导出修复 · Codex · 要兼容哪个版本的 Excel？」下方直接给出原请求里的选项和「查看上下文」。以来源主机、Profile、会话、轮次、请求 ID 和版本标识关联到现有事项。共享[请求模型](../internal/interaction/request.go)，复用[手机端审批校验](../internal/controller/remote_approvals.go#L16-L34)。当前服务仅在客户端携带版本时才比较指纹，新增原处操作应要求能校验版本。若桌面已经答过或原题变化，撤掉旧按钮并告知原因，保留尚未提交的自由文本供用户处理。没有能力保证身份的来源只提供跳转。

**三个小细节。** [Alma 的侧栏](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/desktop-native/internal/app/hds_attention.go#L1-L9)让当前打开的行暂留原组，可避免点按时条目跳位。它的[通知复盘](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/postmortem/653-the-push-did-not-say-which-command.md)说明只问「是否允许」会让人无法在通知里确认对象。Miya [已有部分命令或原因摘要](../internal/notification/text.go)，可补脱敏和中文截断用例。Alma 个人助手的 [Today](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/personal/today.go)会折叠无事发生的运行，并保留消息与附件定位。Miya 已有[近 24 小时自动化简报](../internal/automation/briefing.go)，适合在现有事项增加「离开后」筛选，让低优先级成功记录按需展开。

**验收建议。** 从另一会话打开事项，回答单选题后仍在原滚动位置。桌面与手机同时答、答后立刻出现下一题、断线后收到旧状态三种情况，都只向正确请求交付一次。对比改动前后的进入会话次数、完成一次答复的中位耗时和过期请求误提交数。

## 3. 把普通对话中值得跟踪的一件事，带到验收

### 把已经在做的工作加入看板

[Alma 看板](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/zh/features/legion.md)让等待用户的卡留在进行中，停止后才转待验收，完成留给用户。[代码](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/board/board.go#L1-L47)会等状态稳定 4 秒，避免瞬时停止引起跳动。更有意思的是 [Gather](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/board/gather.go#L13-L52)，它能从已在运行的聊天创建卡，重复同步不会再建相同卡。随后它还会让一个 Agent 读这些对话，补标题和概述。后半步有上下文和调用成本。

Miya 可在原始用户消息的菜单里加「加入事项」。默认只保存[会话引用](../internal/chat/model/ref.go)、具体请求或轮次、原始目标与用户补充的验收标准，已有委派则直接关联。同一条请求再次操作定位到已有事项，同一长对话里的第二个目标可以独立跟踪。没有稳定轮次标识时先保留来源快照并提示限制。取消跟踪不停止会话。第一版无需为生成标题读取所有聊天，也无需新建看板。

### 验收的对象要具体到版本

[Alma Lead 的 PR 跟踪](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/lead/pull.go#L239-L271)和 [Git 适配](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/server/g471_leadpull.go)把工作状态延伸到会话之外。它也暴露一个需要谨慎处理的细节，关闭和合并都可能进入 `settled`。另有[可配置的 CI 修复与次数限制](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/lead/pull.go#L48-L81)，以及[看板完成后关闭关联 Issue 的路径](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/board/issuesync.go#L1-L10)。这些行为的授权范围差异很大。

Miya 有三块基础可直接复用。

- [委派模型](../internal/delegation/types.go)把上下级关系 `ParentTaskID` 与重试、返工关系 `PreviousTaskID` 分开。[事项汇总](../internal/controller/work_inbox.go#L254-L370)能标明显示的是哪次旧结果，委派的验证来源目前标为 `agent_only`，工作区标为 `WorkspaceLiveOnly`。同一目录之后可能又被改过。
- [自动化报告](../internal/automation/report.go)有指标、产物和 `ReportVersion`。[验收入口](../internal/controller/delegation_api.go#L19-L49)已经用委派修订号或自动化报告版本防止误验收。人工确认也有独立身份边界。
- [状态卡](../internal/statecard/statecard.go#L44-L67)保留检查描述、引用、轮次和失效标记。`Checked` 记录作者自述，可以据此定位材料，不能单凭它把状态改成「检查通过」。

**建议把四个结论分开显示。** 下面是期望中的同一张事项卡，示例数据仅用于说明。

| 要回答的问题 | 用户看到的例子 | 结论来自哪里 |
| --- | --- | --- |
| 谁做完了什么 | 第 2 次尝试结束，附样例文件 | 执行记录，标明是否缺报告或借用了上次结果 |
| 交付的具体内容 | PR #42，当前提交 B，样例文件已更新 | 已确认的仓库和对象，或产物的内容版本 |
| 什么被检查过 | 提交 A 的 12 项检查通过，B 仍在运行 | 服务读取到的检查记录、检查对象、结果、采集时间 |
| 人是否接受 | 用户验收过 A，B 尚未验收 | 与对应版本绑定的人工操作，保留历史 |

先支持一个用户明确关联的 PR，只读获取仓库、PR、当前提交、各项检查对应的提交和运行链接。若平台测试的是临时合并提交，还要说明该提交与源分支版本的关系。离线、权限不足或无法对应时显示上次核对时间与未知项。新提交不能沿用旧绿灯，但允许用户查看并明确接受旧成果。已关闭未合并、已合并、已部署、人工验收各自独立。

本地未提交文件可能与 HEAD 完全不同。第一步可只记录选定交付文件的内容摘要，变化后提示「文件已变化」，没有保存副本就不要承诺可取回旧版本。对报告、图片、表格同样适用。验证时至少覆盖同路径替换、上次报告回退、PR 在手机打开期间更新、无权限和 CI 重跑。第一版不自动推送、合并、关闭 Issue 或派发收费修复。

## 4. 多 Agent 协作，先解决「撞车」与「没人继续」

Alma 把几类不同工作做成了不同产品入口。放回 Miya，只需要各借一个机制。

| 机制 | Alma 的做法 | 适合放在 Miya 的位置 |
| --- | --- | --- |
| [Board 看板](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/board/board.go) | 独立任务按执行状态投影成卡 | 在现有事项增加普通会话来源，保留人工验收 |
| [Lead 调度](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/docs/lead.md) | 按引用读执行会话，统一收问题与报告 | 群协调助手只汇总变化和待决定项，能点入证据 |
| [Swarm 共享记录](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/docs/swarm.md) | 带序号的共享发言、明确收件人、可引用先前发言 | 群里标出回复哪条决定、谁必须行动，减少无关成员被唤起 |
| [Legion 计划](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/legion/battle.go#L351-L510) | 分轮次、声明冲突与负责人，重新规划时保留已开始的轮次 | 派活前显示写入范围和依赖，已开始的工作保留归属 |

**派发前。** 可以直接看 Alma 的[官方分工示例图](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/public/legion/zh-briefing.png)。两个任务都准备改 `locales/*.json` 时，明确提示由一人维护、串行执行或用户知情继续。只读审查不占写入范围。范围是计划声明，运行时仍可能越界。Miya 已有[并发限制](../internal/delegation/manager.go)和[并行编辑检查](../internal/checkpoints/manager.go)，可在执行后对照实际差异。遵循[项目设计取舍](domain-decisions.md)，委派不自动建 worktree 或合并，避免遗漏未提交现场。

**派发后。** [Legion 的停滞检测](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/legion/watch.go#L109-L188)先排除有人在做、消息待送达、等待用户、暂停等情况，再读取指挥者状态。普通停滞约 3 分钟后提醒，两次至少相隔 5 分钟，最多 3 次后转用户。被手动停止或已消失的指挥者单独处理。[预算逻辑](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/legion/ops.go#L726-L774)在配置为暂停时停止派新活，允许已有步骤完成，不能当成严格费用上限。

Miya 有[限额与恢复逻辑](../internal/controller/auto_resume.go)、任务通知和稍后复查。缺口更具体，例如三名成员都交卷，协调者却没执行承诺过的最终汇总。只对有明确下一步的计划检查这种状态，先出一条「无人继续」提醒，显示最后进展和可选动作。用户叫停、待审批、重连补发和定时等待都应抑制提醒。不要仅凭一段时间没输出就新开任务。费用不完整时先限制并发、重试次数和时长。

## 5. 让好结果可以复用，保留材料出处

Alma 的[引用关系](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/refs/links.go)与[选取对话片段](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/refs/g396_fromturns.go#L1-L12)让一段工作能带着原始出处进入下一个流程。其[配方逻辑](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/refs/recipes.go#L1-L68)会从对话轮次、工具、附件、写入文件、反复修正等信号识别可提炼的材料。[桌面「提取」动作](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/desktop-native/internal/app/chatview_banners.go#L148-L183)只把提示填进草稿，等人审阅和发送。发现候选、生成内容、启用自动化是三次不同决定。

Miya 的[会话交接](../internal/controller/handoff.go)保留发送时的引用快照，重试时仍使用原材料。[自动化草稿](../internal/automation/draft.go)已经能把自然语言变成受结构约束的设置，[现有 Recipe](../internal/automation/recipe.go)主要描述触发条件。最短的路径是把「从这次结果创建自动化草稿」放在验收之后。

1. 用户选取原始需求、输入示例、被接受的产物和检查方式，预览将发送给模型的内容。默认排除整段聊天、旧凭据和授权决定。
2. 先展示可编辑草稿，参数化日期、路径和范围。模型生成沿用现有显式入口。来源消失时保留可见说明，不静默换成更新的文件。
3. 分开确认试跑、外部操作权限和定时启用。用实际复用次数、首轮试跑成功率和用户关闭建议的比例判断是否值得做自动推荐。

下面两个方向也适合先补充来源信息。

- **交付物。** Alma 有 [Artifacts](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/zh/features/artifacts.md) 与 [Prompt Apps](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/zh/features/prompt-apps.md)。Miya 已有[原生 OpenUI](intelligent-ui.md)和[交互页面](agent-ui.md)。先让用户从产物回到产生它的轮次、版本和检查记录。审批与验收由可信客户端绘制，生成页面只负责表达结果。
- **记忆。** Alma 的[记忆搜索](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/memories/search.go#L1-L17)包含可选查询改写和向量路径。Miya 的[检索](../internal/memory/search.go)、[上下文版本](../internal/memory/context.go)与[来源证据](../internal/memory/manager/evidence.go)更适合作为现阶段的基础。先用跨项目同名术语、已撤销记忆、换说法的同一问题建立评测集。遵守[既有存储与作用域约束](domain-decisions.md)，记忆永远不能赋予权限，不自动改写项目指令文件。

### 四个能少打扰用户的细节

| 具体做法 | 两边的实际差异 | 可以先试什么 |
| --- | --- | --- |
| 让用户知道回复会送去哪 | Alma [私聊接续桌面对话](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/channelcontinue/channelcontinue.go#L237-L298)支持从最近列表选择，拒绝在群聊里接续。Miya [默认私聊用 Bot 主会话、群聊单独映射](../internal/bot/channel/channel.go#L197-L206)，可另配共享策略。[回传逻辑](../internal/bot/channel/manager.go#L381-L422)已经区分委派后续结果与无关的桌面轮次 | 在回复和委派处标出本轮来源、这次结果会发给谁。未来若允许跨渠道接续，先由已配对用户指定一条事项、一个收件人和有效期，允许撤销。群里不枚举私人会话 |
| 把定时与结果投递分开 | Alma [定时任务说明](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/zh/features/scheduled-tasks.md)区分原对话提醒、独立运行和渠道投递。Miya [触发方式](../internal/automation/trigger.go#L15-L35)已有文件变更、条件、前一任务结束、外部唤醒等，也有[条件试跑](../internal/automation/trial.go) | 确认前用一句话列全「何时、在哪、用谁、结果给谁」。试跑会执行命令，要和预览草稿明确区分 |
| 同时工作时保留用户的活动页面 | Alma [浏览器扩展文档](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/website/docs-src/zh/features/chrome-relay.md)约定每个对话使用自己的后台标签页组。Miya [浏览器和终端面板](../internal/ui/view_panel.go#L58-L68)已有归属，[面板命令](../internal/ui/agent_panel.go#L18-L53)还会检查窗口中的活动会话 | 在任务旁显示它打开的页面，提供显式查看入口。切换会话后旧请求不得影响新页面，不自动抢回焦点 |
| 减少多个 CLI 共享技能时的歧义 | Alma [托管技能逻辑](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/herdr/skillinstall.go#L105-L195)为自带技能区分来源，并针对 `/swarm` 与原生命令冲突检查最终落点。Miya [技能管理](../internal/agent/extensions/skills.go)已有独立复制和多定义处理 | 复制前预览实际生效的提供者、影响哪些 CLI、是否和原生命令同名。保留用户主动启用与选择来源的方式 |

## 6. 从 Alma 的复盘反查 Miya，两个可复现的结果

### 6.1 手机发送失败后，同文消息会消掉重试入口

**借鉴点。** Alma 的[自有聊天消息合并规则](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/desktop-native/internal/ledger/ledger.go#L1-L70)把本地乐观消息 ID 放进服务端消息元数据，换成正式消息后仍保留同一行的 `SendKey`。删除也要求证据，旧快照不能任意抹掉更新的实时写入。它的 [herdr 路径](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/desktop-native/internal/herdr/chat_sending.go#L90-L150)另有 `SentAs` 映射，在缺少直接对应关系时仍会用文本与顺序推断。[复盘 629](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/postmortem/629-a-sent-message-was-drawn-three-times.md)描述了同一次发送在气泡、队列、历史间跳变。这里可借的是让一次发送有稳定身份，并区分能确认的事实与只能推测的对应关系。

**Miya 目前有两套不同的判断。**

1. 服务端[发送回执](../internal/controller/phone_receipts.go)用 `RequestID` 和包含附件的请求摘要识别重复提交，跨连接保留，最多 512 条。重启或淘汰后，查不到回执只能确定状态未知。[短时重连回放](../internal/controller/phone_resume.go#L15-L38)另外保留限定时间和大小的帧。
2. [手机发送转内部请求](../internal/controller/remote_mobile_features.go#L40-L53)时没有把普通消息的发送 ID 一路带到内容回显。[接收确认帧](../internal/mobile/mobile_send.go#L394-L441)会核对 ID，但[把发件箱气泡与历史、队列对应](../internal/mobile/mobile_send.go#L275-L355)时使用处理过的文本、附件数量、发送前已有消息和队列 ID、已有同文次数等。它能处理多次本地同文发送，却可能把其他来源的新消息算到本次发送上。

**复现。** 同一已存在会话，手机发「继续」，请求 ID 为 `p1`。注入与[后台超时未受理分支](../internal/controller/remote_host.go#L552-L593)一致的 `sent` 错误帧，确认发件箱已有失败项。用真实的 `ThreadSync.Update` 构造增量，加入一条标明来自另一会话的 `user` 消息。仅改变这条消息的文本，再调用 `ReceiveThread`。正确预期是两组都保留本次失败项。

| 另一条消息 | 手机包内断言，重复 3 次 | 离屏界面，改变先后顺序和来源 |
| --- | --- | --- |
| 文本不同 | 3 次保留失败项 | 6 / 6 保留错误和重试 |
| 同为「继续」 | 3 次失败项被移除，断言失败 | 6 / 6 错误和重试消失 |

界面实验为两种时序（先到增量或先报失败）乘三种位置或来源（普通历史、队列、带另一会话署名的历史）乘两种文本。界面组直接调用 `Sent`，包内断言另走携带 ID 的 `receiveSendFrame`。这是可复现的客户端状态问题，尚未测得真实设备上的发生频率，不能据此断言服务端丢失消息或执行了两次。

**修复顺序。**

- 先从状态机上分开明确未受理、受理结果未知、已受理待回显。明确未受理时，即使相同内容先到，也要保留编辑与重试，直到用户主动处理或同一请求有确凿的新结果。区分状态应依靠协议语义，避免匹配错误文案。
- 把一次逻辑发送的关联标识从手机带到排队、入历史及增量回放，放在消息元数据里。可以复用有作用域的请求 ID，保持与委派执行 ID 分离。匹配标识优先，旧端没有标识时保守处理，明显属于其他来源的消息不能确认为本次发送。
- 兼容[断线后迟到回显](../internal/mobile/mobile_send_test.go#L197)和[两次本地同文发送](../tests/integration/mobile_send_test.go#L220)的既有行为。回归还要覆盖同名不同内容的附件、队列转历史、切换主机、旧会话重载、回执过期和编辑后重发。不能把所有失败都永久锁住，也不能因查询无记录直接补发。

### 6.2 Git 变更列表按视口构建可降低切换开销

[Alma #349](https://github.com/yetone/alma/issues/349) 和[复盘 630](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/postmortem/630-thirty-thousand-changed-files-every-frame.md)涉及 29,734 个变更文件。Alma 的[等高列表](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/desktop-native/internal/app/artifacts_git_sections.go#L316-L352)只构建视口附近的行。Miya 的触发条件不同，[变更列表](../internal/widgets/git_panel.go#L168-L250)在最高 180 的滚动区域里遍历所有文件，选中文件触发动态区域重建。未操作的空闲帧没有重建这些节点。

**隔离对照。** 只在临时副本用 Go `-overlay` 将列表换成项目[文件树](../internal/ui/view_panel.go#L952)和[对话视图](../internal/chat/view/conversation_view.go#L846)已用的 `ui.List`，继续使用原行组件、路径键和滚动状态。下表两列都是 Miya。Alma 仅提供问题线索。

| 布局 | 文件数 | 原实现中位耗时 | 原型中位耗时 | 切换时新建节点数，原实现 → 原型 |
| --- | ---: | ---: | ---: | ---: |
| 桌面 | 40 | 0.274 ms | 0.177 ms | 248 → 70 |
| 桌面 | 400 | 2.466 ms | 0.127 ms | 2,408 → 70 |
| 桌面 | 2,000 | 31.102 ms | 0.123 ms | 12,008 → 70 |
| 触控 | 40 | 0.186 ms | 0.100 ms | 248 → 49 |
| 触控 | 400 | 2.340 ms | 0.098 ms | 2,408 → 49 |
| 触控 | 2,000 | 30.741 ms | 0.093 ms | 12,008 → 49 |

- **方法。** Apple M5 Pro，Go 1.27.4，darwin/arm64。用 `ui.NewTester` 构造 760 × 740 和 390 × 740 的离屏组件，传入合成文件列表。预热后测 `SelectFile(1)` 到下一次 `Frame()` 返回，统计该步 `Remakes().Made` 的总和。新旧交替，各 9 次。两组空闲帧都新增 0 个节点。
- **稳定性。** 桌面 2,000 行原实现范围为 28.603 至 34.254 ms，原型为 0.102 至 0.135 ms。用独立脚本从同一提交重新导出，再跑 9 轮，两个中位数分别为 29.720 和 0.113 ms。该步累计分配量中位数由约 17.0 MiB 降至 0.22 MiB。这里的分配量不等于常驻内存。
- **显示和操作。** 另用 200 行、两种宽度、明暗两套主题，分别检查初次打开、选第二行、滚到底、选倒数第二行后保持滚动位置。16 对 PNG 文件逐字节相同，点击和末行可达断言通过。
- **结论边界。** 差异主要来自构建节点数。没有计入 [Git 数据采集](../internal/project/git/diff.go)、真正加载单文件差异、网络或真机 GPU。小列表的绝对收益有限。生产实现还需检查刷新时的增删重排、重复路径、长文件名、键盘与辅助功能、字体缩放和真实设备。回归优先约束「固定视口下节点数不随总行数线性增长」，避免在 CI 写死毫秒阈值。

## 7. 开发方式也值得借

Alma 有两种值得迁移的质量实践。

1. [黑盒契约测试](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/contract/ct_helpers_test.go#L1-L15)让同一组 HTTP 和 WebSocket 行为在不同后端上运行，测试还声明自己覆盖了哪些路由。[终端提示样本](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/server-go/internal/herdr/testdata/alertask-screens.json)把一类难以靠静态截图验证的输入单独保存。Miya 可把现有 [Agent 提问测试](../tests/integration/adapter_questions_test.go)扩成一份能力表。分别标明每种适配器可以直接回答的问题、必须回原会话处理的问题和不支持的操作。回放「提出两题 → 手机答一题 → 桌面完成 → 旧响应迟到」等事件，检验状态与副作用。
2. [终端复盘 670](https://github.com/yetone/alma/blob/6d050127281b0bde1061bb886db328da3fe68548/postmortem/670-an-old-prompt-in-the-middle-of-the-output.md)把平台实录变成去标识的测试输入，也写清哪些版本只做了模拟。Miya 可以为跨端故障保留最小事件顺序、错在哪条状态规则、旧版应失败的断言、修复后仍未覆盖什么。涉及界面的高基数问题同时保存操作断言、节点上限、局部截图。此次同文消息和大列表就是两个可纳入的样本。

**本次验证范围。** 固定版本下，Alma 96 个定向顶层测试通过，覆盖 Lead 提问和 PR（18）、Board 与 Gather（25）、Legion 停滞（12）、桌面消息合并（28）、私聊接续（5）、Today（6）、配方文本规则（2）。Miya 106 个定向顶层测试通过，含发送与重连、等待、状态卡、委派、自动化、审批和验收等 80 项，Bot 渠道与扩展 24 项，以及跨会话审批和桌面、手机快照 2 项。快照测试共生成 18 张图片。两组测试的范围不同，计数不代表质量排名。第 6 节的新增实验单独统计，其中同文失败断言按预期暴露问题。未执行两个项目的完整测试、真实 CLI、收费模型或跨设备端到端联调。

## 8. 建议的实施顺序

下表的工作量是相对判断。低表示单组件或局部状态，中表示需要服务和跨端一起改，高表示引入新运行环境或外部系统。排序按已知影响、验证依据、现有代码可复用度和失败代价综合决定。

| 顺序 | 最小可交付改动 | 工作量 | 通过条件 |
| --- | --- | --- | --- |
| 1 | 明确未受理的发送项保留重试，随后贯通发送标识 | 低 → 中 | 12 种顺序与来源对照符合预期，迟到回显及重复发送无回归 |
| 2 | Git 变更列表按视口构建 | 低 | 2,000 行时节点有界，选中、滚动、刷新和双主题一致 |
| 3 | 事项内回答有版本标识的单选题 | 中 | 两端争答只生效一次，旧响应不覆盖新题，答后停在原处 |
| 4 | 当前请求加入事项，保留尝试、交付文件版本与人工验收 | 中 | 再次加入不重复，旧版报告不冒充新版，文件变化可识别 |
| 5 | 只读接入明确关联的 PR 与检查结果 | 中至高 | 新提交、关闭未合并、无权限都不会显示错误的通过状态 |
| 6 | 验收后生成可编辑的自动化草稿 | 中 | 来源可追，草稿未授权前无执行、无定时、无权限继承 |
| 按需 | 写入冲突提醒、无人继续提示、外部会话只读发现 | 中至高 | 分别以真实的并行冲突、遗漏收尾、外部启动占比决定投入 |

如果只做一个面向用户的新功能，选第 3 项。它直接复用现有的手机连接、跨会话审批和事项入口，最容易验证能否减少切换会话的次数。若主要用户已经在 herdr 或多台 SSH 主机上开工，则优先验证外部会话只读发现。暂缓整套组织层级、独立团队频道、自建通用模型平台和无界自动修复。它们需要长期维护独立的运行、权限和支持体系，对「我现在该答什么、这次到底验了哪一版」帮助有限。
