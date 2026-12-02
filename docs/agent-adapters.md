# Agent Adapter 契约

Miya 的桌面和手机按统一契约使用 Agent。Agent 的模型、命令和运行能力可以不同，界面根据能力和元数据展示，不按 Codex、Claude Code 的 ID 分派行为。

本设计参考本地 `codex-host`（`25edfd8b`）的 [`HarnessAdapter` / `HarnessSession`](https://github.com/daodao97/codex-host/blob/25edfd8b/packages/harness-adapter/src/text-session.ts)：适配层处理原生语义，Host 使用公共数据和操作，Renderer 不导入原生 SDK。Miya 沿用现有会话快照和服务传输，没有另建事件总线或动态插件系统。

## 依赖与职责

```mermaid
flowchart TD
    UI[桌面 / 手机 / 共享视图] --> Contract[agent.Controls / interaction / model]
    UI --> Projection[chat/presentation · 统一消息展示]
    Host[controller · 工作区与调度] --> Adapter[agent.Adapter]
    Native[agent/codex / agent/claude] -.实现.-> Adapter
    Native --> Protocol[各自 native 子包]
    Adapter --> Meta[agentmeta · 内置声明]
    UI --> Meta
```

- `internal/agent.Adapter` 定义会话发现、历史加载、发送、停止、归档、删除、挂起、重发、插话、运行快照和类型化交互响应。接口不接收 `*Controller`，也不导入原生客户端或界面包。
- `internal/agent.Controls` 是界面使用的较小接口，包括状态、模型、推理档位和命令目录。设置是已经绑定工作区的 `agent.Setting`，无需再包装一组回调。
- `internal/agent/codex` 和 `internal/agent/claude` 保存具体 Adapter。原生客户端、进程协议及历史解析分别位于各自的 `native/` 子包。发送、恢复、停止、归档、重发、插话、流事件归并、请求解析和响应编码由对应实现负责。
- `Controller.Adapters()` 只组装绑定本工作区的实现。`agent.Workspace` 提供会话存储、调度、记忆与队列，`agent.Executions` 提供任务协调；各实现的 `Host` 扩展声明自己需要的连接状态与应用服务。实现包不导入 Controller、桌面、手机或 appmodel。窗口设置和运行状态不会通过全局 Adapter 对象共享。
- 连接、账号服务、目标任务和跨项目目录仍由现有应用服务管理，通过 Host 桥接。原生会话与这些应用服务的协调继续使用既有状态，尚未改成独立 Session 对象或动态插件生命周期。
- `internal/agent/catalog` 是内置 Agent 的声明目录，集中保存稳定 ID、名称、图标、能力、命令路由、停滞提示时间和订阅配额入口。会话引用验证与界面使用同一份声明。

## 命令和模型

所有 Agent 进程及其命令发现、登录、用量查询、自动化生成和记忆提取共用 `internal/processenv` 的工具路径规则。启动环境先应用显式变量覆盖，保留已有 PATH 的优先顺序，再追加可执行文件目录和缺失的常见工具目录（Homebrew、`~/.local/bin`、npm、Bun、Volta、Cargo、`~/go/bin`）。命令查找也使用同一组目录，避免 CLI 能启动但它调用的工具找不到。该机制不依赖 Agent ID，不执行 shell 初始化文件，也不修改后台进程的全局环境；隔离任务继续只传入原有的变量集合。已有进程在下次启动时获得新环境。

Pi 启动时默认通过 `--system-prompt <文件路径>` 加载内置的 `internal/agent/pi/native/assets/miya-system.md`。运行时文件保存在 Miya 状态目录的 `pi/miya-system.md`，随内置内容更新；要自定义提示词，在设置的「Pi 启动命令」中显式指定 `pi --system-prompt /绝对路径/custom-system.md`。这会替换基础提示词，并保留 pi 加载的项目指令、技能和附加提示词。新的提示词在下次启动 pi 进程时生效，已有常驻进程继续使用启动时的配置。

`Commands(project, load)` 返回 `CommandCatalog`。`load=false` 只读缓存，供草稿样式计算；`load=true` 可以启动原生命令发现。`Known` 区分“目录为空”和“目录尚未加载”，`Native` 表示除 Miya 自己的控制命令外，其他斜杠命令交给 Agent。合并目录时 Miya 控制命令优先，名称忽略大小写去重。

桌面根据目录过滤和路由命令，不判断具体 Agent。手机读取服务端下发的 `AgentOptions` 和目录，命令请求、响应及缓存都包含 Agent ID；同一项目的不同 Agent 不会共用命令缓存。旧版未带 ID 的命令响应仍按原有 Claude 原生命令目录解释，这个兼容规则集中在声明层。

`ModelOptions()` 由各 Adapter 生成模型标签、可用推理档位和默认档位。手机协议层只转换和校验公共选项，不再读取 Codex 模型结构或对 Claude 做特判。

## Antigravity

在设置 → 通用 → 智能体中启用 Antigravity。Miya 使用工具路径规则查找 `agy`，复用 CLI 已缓存的账号和设置。每轮在工作区启动 `agy acp`，用 stdio NDJSON 交换 ACP v1 JSON-RPC 报文，轮次结束后关闭会话和进程。新一轮使用同一个原生会话 ID 恢复上下文。[Google Antigravity ACP 文档](https://antigravity.google/docs/cli/acp/) · [ACP v1 会话协议](https://agentclientprotocol.com/protocol/v1/session-setup)

| ACP 方法或更新 | Miya 行为 |
| --- | --- |
| `initialize` | 协商版本，读取历史、恢复、关闭、附加工作区、图片和 system prompt 能力 |
| `session/list` | 分页发现当前项目的会话，跳过已归档、已删除和用于探测目录的会话 |
| `session/new`、`session/resume`、`session/load`、`session/close` | 新建、续聊、回放和关闭。Miya 保存已发送轮次的展示记录，导入的会话可通过 `load` 回放 |
| `session/set_config_option`、`config_option_update` | 应用模型、`thought_level` 和模式。旧式模型和模式字段通过 `session/set_model`、`session/set_mode` 处理 |
| `available_commands_update` | 更新按项目缓存的斜杠命令目录，经公共 Agent 契约送到桌面和手机 |
| `session/prompt`、`agent_message_chunk`、`agent_thought_chunk` | 发送文本及支持的图片，流式归并回复和推理内容，按 `stopReason` 结束轮次 |
| `tool_call`、`tool_call_update`、`plan` | 按工具 ID 合并活动、结果和文件变更，更新计划；显式的 Miya MCP 调用名称和参数进入通用调用身份校验 |
| `session/request_permission` | 投影到类型化审批。批准和拒绝仅选择本次操作的选项，取消返回 `cancelled` |
| `session/cancel` | 发送取消通知；等待超时则停止该轮的 CLI 进程 |

Miya 服务通过 `mcpServers` 传入名为 `miya` 的 stdio 服务，沿用其他 Agent 的 IPC 和 WSL 启动参数。会话声明支持附加提示词时，Miya 传入 `_meta.antigravity.systemPrompt.append` 字符串，提供 Miya 工作方式和工具说明。目录探测与历史回放不注入 MCP。发现模型和命令需要打开一个临时原生会话，Miya 关闭并隐藏探测会话，CLI 可以保留它的记录。

| Miya 权限 | ACP 行为 |
| --- | --- |
| 请求时确认 | `default`，把 CLI 提出的审批交给用户 |
| 失败时确认 | `auto`，由 CLI 分类，余下的审批交给用户 |
| `read` | `plan`，只自动通过 CLI 标记的读取、搜索和 Miya 只读 MCP 工具请求 |
| `edit` | `accept-edits`，由 CLI 自动批准工作区文件编辑。剩余申请沿用 `read` 的审批规则 |
| 完全授权 | `default`，自动选择 CLI 给出的 `allow_once` |

权限映射依赖 CLI 模式和它实际发出的审批请求。CLI 自己的权限规则可以优先于模式，`plan` 本身只提供规划指令。Miya 启动命令不传 `--dangerously-skip-permissions`。[Google Antigravity 执行模式](https://antigravity.google/docs/cli/modes/)

归档和删除只影响 Miya 的会话列表和本地历史副本，原生历史由 CLI 管理。独立安装的 CLI 支持检查版本和自升级，规则见下文。Miya 尚未接入 CLI 登录流程、第三方模型 Provider、插话、原生后台任务清单和回退重发。运行快照只使用活动 ACP 进程的 PID。文本与图片输入可用，普通附件以路径交给 CLI。实机验证可用 `MIYA_AGY_LIVE_BINARY=/path/to/agy go test -run TestLiveACP -v ./internal/agent/antigravity`，需要已登录的 CLI 和可用的回环端口。

启用 Antigravity 后，菜单栏和账号设置通过 `agy -p /usage --output-format json` 读取 CLI 登录账号的额度。该命令由 CLI 直接处理，不调用模型，也不创建会话。Miya 从 `command.data.groups[].buckets[]` 读取剩余额度和重置时间。多个模型组时，窗口名前加组名。ACP 的 `usage_update` 表示会话上下文窗口用量。套餐名留空，账号用量只支持读取。

## 模型 Provider

设置 → 通用 →「模型 Provider」可以添加自己的 Provider：名称、API Key、模型列表，以及它支持的每个协议的 Base URL。一个 Provider 可以同时开启多个协议：Anthropic Messages（Base URL 是 `ANTHROPIC_BASE_URL` 接受的根地址，不含 `/v1`）、OpenAI Responses、OpenAI Chat Completions（后两者 Base URL 以 `/v1` 结尾），共用同一个 Key 和模型列表。Provider 下为每个智能体提供一个开关；一个智能体同时只用一个 Provider，在另一个 Provider 上打开会关掉原来的。智能体通过自己支持的协议连接：Claude Code 用 Anthropic Messages，Codex 用 OpenAI Responses，Pi 按 Anthropic → Responses → Chat 的顺序选 Provider 开启的第一个；Provider 没有对应协议时开关禁用。「获取模型」依次尝试各协议的模型列表，同时验证 URL 和 Key。旧版单协议配置在读取时自动转换。

配置保存在 Miya 状态目录的 `providers/providers.json`（权限 0600），只由后台服务读写；窗口和快照只拿到不含 Key 的视图（Key 末四位用于识别）。Provider 只作用于 Miya 启动的进程，追加在用户启动命令之后，不修改 `~/.claude`、`~/.codex`、`~/.pi`，也不读写各 CLI 的登录凭据；关掉开关即恢复 CLI 自己的配置和账号（`internal/agent/provider`）：

- Claude Code：在状态目录写 `providers/claude-<id>.json`（0600），以 `--settings` 传入。它的 `env` 设置 `ANTHROPIC_BASE_URL`、`ANTHROPIC_AUTH_TOKEN`，清空 `ANTHROPIC_API_KEY` 和 Bedrock、Vertex 等云端开关；有模型时，`ANTHROPIC_MODEL` 和 opus/sonnet/haiku 别名都指向第一个模型。`--settings` 优先于用户的 `settings.json`，避免用户 `env` 里的同名变量覆盖进程变量。启动命令中能读取的 `--settings` 先合并进这个文件、Provider 的值在上；读不到的原样保留。对话、记忆提取和自动化使用同一份参数。
- Codex：每个开启了 Responses 协议的 Provider 都以 `-c model_providers.miya-<id>.*`（`wire_api = "responses"`，`env_key` 指向只放在进程环境里的 Key 变量）传给 app-server，选中的一个再设 `model_provider` 和 `model`。未选中的表也一并传入，因为 Codex 线程记住启动时的 provider，缺表就无法再打开。模型选择器显示 Provider 的模型。配置变化后，app-server 在没有 Codex 轮次运行时立即重启，否则等最后一个轮次结束再重启，不中断运行中的轮次。
- Pi：Miya 的扩展按所选协议（`MIYA_PI_API`）注册 `anthropic-messages`、`openai-responses` 或 `openai-completions` provider，模型列表来自 Provider。没有为 Pi 打开 Provider 时，仍沿用 Claude Code 配置中的 Anthropic 兼容端点。已在运行的 pi 进程保留启动时的 Provider，新会话生效。

Codex 和 Pi 只能使用 Provider 列出的模型，开启后没有模型时设置页会提示。

## CLI 版本与升级

设置中的智能体列表通过 `internal/agent/cliupdate` 异步读取当前版本和可升级版本，参考 magpie 按原安装来源升级的做法。Codex、Claude Code 和 Pi 支持识别 Homebrew、npm、Bun、pnpm 及适用的官方独立安装器；npm 保留原安装前缀，并优先使用该安装器对应的 Node。无法确定来源的 CLI 只展示版本并提示使用原安装方式升级。

Antigravity 根据系统和架构读取官方版本清单 `manifests/<GOOS>_<GOARCH>.json`。Miya 解析 `agy` 的真实路径，独立安装（如 `~/.local/bin/agy`）有新版本时可非交互运行 `agy update`，命令超时为 5 分钟。真实路径落在 Homebrew 的 `Cellar`、`Caskroom`、`node_modules` 或 `.app` 包内时只展示已安装版本。Windows 原生环境仅对可解析的 `.exe` 提供自升级。WSL 在所选发行版内通过 `uname -m` 选择 `linux_amd64` 或 `linux_arm64` 清单，并在同一发行版内执行升级。架构或归属无法确认时只展示已安装版本。

检查和升级由后台 Controller 执行，窗口通过可选的 `AgentUpdates` 状态同步进度、错误和升级前后版本。升级串行执行，升级期间后台保持忙碌。执行前重新检测安装来源，命令退出成功后重新读取并确认实际版本变新。已有智能体进程继续运行，新版本在后续进程启动时生效，不主动重启共享 Codex app-server。新增 Agent 时，需要在升级包中声明版本来源和安装归属识别规则。

### 安装和 Windows / WSL

未安装且有安装器的内置智能体在设置 → 通用 → 智能体中提供“安装”按钮。Antigravity 未安装时显示“未找到 CLI”。Claude Code 和 Windows 原生环境中的 Codex 使用各自的官方独立安装器。macOS、Linux 和 WSL 中的 Codex 优先通过 npm 安装，找不到 npm 时使用官方独立安装器。Pi 需要 Node.js 和 npm。通过 npm 安装的 CLI 写入 Miya 管理的 `agents/npm` 目录。安装程序退出后重新检查 CLI 版本，若无法找到或验证则显示失败并允许重试。

Windows 的 npm shim 只有同时匹配包清单和脚本入口时才按 Node 入口直接启动，避免 `cmd.exe` 把提示词、JSON、空格与特殊字符解释成命令。其他 `.cmd/.bat` 通过受限的批处理启动器执行；不支持安全传递的展开符、引号或换行会明确报错。工具查找补充用户 npm、Claude、Bun、pnpm、Volta 和系统 Node 目录，并读取当前注册表 PATH；安装后无需重启 Miya 才能发现新 CLI。

Windows 服务端的智能体列表上方提供“在 WSL 中运行智能体”和发行版设置，留空使用默认发行版。需要先安装 WSL 和相应 Linux 发行版；Miya 不自动安装 Windows 系统组件。设置随服务状态同步，远程窗口也操作服务端的环境。切换前要求当前任务与安装/升级结束，再重连空闲的 Codex app-server；升级本身不会重启会话。

WSL 模式的检测、安装、升级、登录、用量和新会话均在所选发行版运行，不把 Windows PATH 或默认账号目录传入 Linux。Claude 配置和历史从对应发行版的目录读取；Miya 的 MCP 进程通过 WSL interop 调用 Windows 可执行文件。WSL 中安装到 `$HOME/.local/share/miya/agents/npm` 的 npm 包可被后续会话发现。工作区、附件和协议中的结构化路径进行 Windows/WSL 转换，支持盘符路径、该发行版的 UNC 路径以及自定义 automount 根目录；提示词和正文不做路径替换。

Windows/Linux 交叉编译只验证编译兼容性，不能代替 Windows 原生或 WSL 实机运行验收。

## 消息和交互

`model.MessagePresentation` 描述正文、活动标题、图标、文本格式、文件变更和计划步骤。新接入可以直接提供它。既有快照里的原生 Item 和 Claude 命令封套由 `internal/chat/presentation` 投影；视图不解码它们。共享 Activity 保存中立元数据，并保留不透明的旧字段供缓存和跨版本通信往返；原生历史、计划、目标和子任务的转换位于对应 Agent 的 projection 包。渲染一条活动时复用同一份投影，复制和编辑也使用已规范化的正文。

`interaction.Request` 描述审批、问题、表单和桌面接管，`interaction.Response` 描述允许、拒绝、取消、提交和跳过。桌面经 `Host.Answer` 调用 Adapter；手机发送同一类型化响应，服务端先执行共享校验，再交给 Adapter 编码。各 Adapter 保留自己的原生响应语义。Codex 包保留原有类型名作为原生 API 的兼容别名，类型定义与表单校验归公共契约所有。

现有 JSON 字段和协议版本保持兼容，新增字段均为可选。新手机同时发送旧响应载荷，旧后台仍能处理；新后台继续接受旧手机的响应。原有请求未提供新增元数据时，其 JSON 和审批指纹不变。审批内容或显式类型变化仍会改变指纹，防止对过期内容确认。

## 接入与验证

新增内置 Agent 时，在 `internal/agent/<name>` 实现公共 `agent.Adapter` 和所需的 Host 端口，再增加声明与工作区绑定工厂，输出公共会话数据、模型选项、命令目录和交互。能力缺失应如实声明；不要为统一外观伪造模型、配额或原生命令。若原生快照需要额外解码，放在适配或消息投影层。桌面、手机、共享视图和通用控件不需要增加 Agent ID 分支。

`TestViewsDoNotKnowAgents` 解析所有视图源文件及公共 Adapter 包的 Go 语法，禁止导入原生客户端、Controller，禁止具体 Agent 常量与协议路由值。`TestAgentImplementationsDoNotImportControllerOrViews` 检查具体实现的依赖方向。契约测试以第三种 Agent 检查桌面命令路由、手机目录和规范化工具渲染，并覆盖工作区隔离、类型化审批校验及旧 JSON 指纹。原有双端布局、交互与协议测试继续保留。

## 本轮验证

- 全量竞态回归：1241 项通过、26 项跳过；随后对最终命令状态展示及兼容细节的定向竞态回归通过。
- `go vet ./...` 通过；核心 Adapter、Host 与契约测试的 `gopls check` 无诊断。
- macOS arm64、iOS arm64 模拟器构建通过；Linux amd64、Windows amd64 交叉编译通过。
- 真实模型、真实远端、可选快照和设备测试仍按原有环境开关跳过。本轮未安装应用或切换生产后台。

Agent 的 MCP 启动参数和访问确认依赖 `internal/mcp/config`、`internal/mcp/access`；协议与工具服务边界见 [MCP 范围与边界](mcp-boundaries.md)。

账号模型、订阅配额与能力目录分别位于 `agent/account`、`agent/quota`、`agent/catalog`。配额通过 Provider 合同接入，具体读取器在各 Agent 的 quota 子包；入口 integrations 负责组合，界面通过 Environment 注入服务。自动化的结构化生成同样通过 DraftGenerator 接入，原生命令与输出解析留在各 Agent 的 generation 子包。记忆管理器依赖工作器接口，旧审批回复由 interaction/legacy 编码，避免通过功能模型把 SDK 间接带入界面。
