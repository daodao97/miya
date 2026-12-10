# Agent Profile：多账号与自定义 Provider 支持设计

- 状态：设计提案，待实现与验证
- 目标仓库：Miya
- 现状依据：仓库 `6fd2e58` 的代码结构
- 范围：Codex、Claude Code、Pi、Antigravity，以及 Miya 桌面、移动端和后台服务相关调用链

## 1. 背景与目标

当前 Miya 中每种 Agent 只有一套账号、启动配置、模型选择及运行状态。虽然可以创建多个自定义 Provider，但每种 Agent 只能启用一个 Provider。这使以下场景无法在同一 Miya 实例中可靠并行：

- 同一种 Agent 使用多个官方账号（例如个人和工作账号）。
- 同一种 Agent 同时使用官方订阅和第三方 API。
- 不同对话独立选择 Provider、模型、推理等级和启动环境。
- 账号及 Provider 之间独立登录、退出、查询配额、重连和恢复历史对话。
- Automation、Delegation、Memory、Translation、Bot 等后台任务使用明确的执行身份，而非跟随全局当前账号变化。

本设计引入 **Agent Profile（Agent 运行实例配置）**，将 Agent 类型与实际运行实例分离，复用现有 Agent Adapter、Provider 和原生 CLI，避免重新实现各平台 OAuth 或在全局配置之间反复切换。

### 1.1 第一版范围

支持手动新增、编辑、归档 Profile；原生账号和自定义 Provider；独立配置目录、模型、推理等级与启动参数；新建对话选择 Profile；同 Agent 多 Profile 并行运行；独立账号状态、历史恢复和向后兼容。

第一版不引入账号池、自动轮询、自动负载均衡、配额耗尽后的自动账号切换、自动跨账号迁移或跨 Provider 会话转换。Antigravity 多账号能力须以原生凭据隔离的验证结果为准，不对尚未验证的组合承诺支持。

## 2. 现有架构与问题

以下路径相对于仓库根目录。

| 现有代码 | 现状与限制 |
| --- | --- |
| `internal/agent/provider/provider.go` | `Config.Use map[string]string` 将 Agent 类型映射到唯一 Provider；`Config.For(agent)` 返回全局选择；`Provider.Apply` 生成随机 `p` + 8 位 hex ID。 |
| `internal/agent/provider/launch.go` | Codex app-server 注入所有兼容 Provider 配置和 Key，再选择一个默认 Provider；Claude 生成以 Provider ID 命名的 settings 文件。 |
| `internal/controller/providers.go` | 全局 Provider 状态、Claude 启动参数缓存、Codex launch 和 stale 状态；变更 Provider 可能触发整个 Codex app-server 重启；`codexBusy()` 按全局 `AgentCodex` 判断忙碌状态。 |
| `internal/controller/agent.go` | `BackendOf(t)` 仅通过 `model.ThreadAgent(t)` 查找 Adapter；`BackendFor(id)` 当前还存在回退到第一个 Adapter 的行为。 |
| `internal/controller/agent_hosts.go` | Codex Client、Claude 启动配置及模型状态由 Controller 单实例持有；Codex `FindThread` 主要通过原生 session ID 查找。 |
| `internal/controller/chat_controller.go` | `Connect()` 使用全局 Client、Connecting、connectionID、connectionCancel；连接、事件、历史、模型加载和断线处理均按单实例设计。 |
| `internal/controller/agent_accounts.go` | 账号可用性按 Agent ID 管理，非 Profile ID。 |
| `internal/controller/account_login.go` | 登录 Manager 使用当前 Codex Client，需绑定实际目标 Profile。 |
| `internal/controller/conversation_agent_config.go` | 对话级 AgentConfig 仅覆盖 Model、Effort 等选择，不区分执行账号。 |
| `internal/chat/model/model.go`、`types.go`、`ref.go` | Thread、SendRequest、ThreadRef 缺少 Profile 身份；`ThreadRef.URL()` 为三段式 `miya://<source>/thread/<backend>/<sessionId>`。 |
| `internal/agent/claude/native/transcript/native.go` | `ConfigOverride` 为 package 全局变量，历史读取不能同时隔离多个 Claude 配置目录。 |
| `internal/controller/agent_pi.go` | Pi 默认隐式读取全局 Claude Provider 配置。 |
| `internal/agent/antigravity/quota/auth.go` | 已使用 `ANTIGRAVITY_GEMINI_DIR`，但部分凭据检查依赖系统凭据存储中的固定标识，不能仅靠目录推断账号隔离。 |

单纯把 `provider.Use` 改成一对多，或仅在 Thread 增加 `ProviderID`，都不能解决原生账号、进程生命周期、历史目录和事件路由之间的隔离问题。核心是改变 Agent 的运行时身份及对话绑定方式。

## 3. 总体架构

```mermaid
flowchart TD
    A[Agent Type / Adapter] --> P1[Codex · Personal]
    A --> P2[Codex · Work]
    A --> P3[Codex · Custom API]
    A --> P4[Claude · Max]
    A --> P5[Claude · Custom API]
    V[Provider Store] --> P3
    V --> P5
    P1 --> R1[Profile Runtime A]
    P2 --> R2[Profile Runtime B]
    P3 --> R3[Profile Runtime C]
    P4 --> R4[Thread Processes D]
    P5 --> R5[Thread Processes E]
    R1 --> T1[Thread A]
    R2 --> T2[Thread B]
    R3 --> T3[Thread C]
    R4 --> T4[Thread D]
    R5 --> T5[Thread E]
```

| 对象 | 职责 |
| --- | --- |
| Agent Type | 定义 CLI、原生通信协议、能力、生命周期和 Adapter 实现。沿用 catalog 中已有 Agent ID。 |
| Provider | 定义服务名称、API Key、协议 Endpoint、可用 Models。继续复用现有 provider package。 |
| Agent Profile | 绑定一种 Agent 类型、认证模式、Provider、原生配置目录、启动环境及默认模型选择。 |
| Runtime | 按 Profile 管理连接、进程、缓存、状态及事件；按各 Agent 实际协议选择运行时模型。 |
| Thread | 持久化绑定具体 Profile，并持有原生 session ID、模型覆盖等会话状态。 |

**Agent 决定如何执行；Profile 决定以什么身份执行；Provider 决定请求发送到哪里；Runtime 管理进程生命周期；Thread 持久化执行身份。**

同一种 Agent Type 可以创建多个 Profile；一个 Profile 可以运行多个 Thread；同一个 Provider 可以被多个兼容 Profile 引用。Provider 本身不再决定哪个 Agent 正在使用它。

## 4. 数据模型与持久化

### 4.1 Profile

建议新增 `internal/agent/profile`，集中处理定义、持久化、迁移、解析和校验。以下 Go 结构为目标设计示意，不是最终 API 签名：

```go
type AuthMode string

const (
    AuthNative   AuthMode = "native"
    AuthProvider AuthMode = "provider"
)

type Profile struct {
    ID         string            `json:"id"`
    Name       string            `json:"name"`
    Agent      string            `json:"agent"`
    Enabled    bool              `json:"enabled"`

    AuthMode   AuthMode          `json:"authMode"`
    ProviderID string            `json:"providerId,omitempty"`

    ConfigDir  string            `json:"configDir,omitempty"`
    Command    string            `json:"command,omitempty"`
    Env        map[string]string `json:"env,omitempty"`

    Model      string            `json:"model,omitempty"`
    Effort     string            `json:"effort,omitempty"`
}

type Config struct {
    Version  int               `json:"version"`
    Profiles []Profile         `json:"profiles"`
    Defaults map[string]string `json:"defaults"` // Agent -> Profile ID
}
```

#### ID 规范与冲突规则

- **格式与校验**：`Profile.ID` 必须符合 1–64 位小写字母、数字与连字符的严格模式（单字符 `^[a-z0-9]$` 或多字符 `^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`），禁止路径分隔符、`.`、`..`、空白字符或控制字符；ID 一经创建不可修改（仅显示名称 `Name` 可编辑）。
- **目录与环境变量映射防碰撞**：推导 Profile 子目录时，将 ID 作为安全单级目录名拼接在 Profile 根目录下，并在写入前校验 `filepath.Clean` / `filepath.EvalSymlinks` 结果未逃逸出合法目录且不与其他 Profile 重复；生成环境变量名时（如 Codex Provider key 变量），须对 ID 做可逆编码或携带唯一后缀，避免 `foo-bar` 与 `foo_bar` 发生变量名碰撞。

#### 约束

- ID 为稳定、唯一、可持久化的标识，不依赖显示名称，不接受路径穿越字符；名称可修改。
- Agent 必须是 catalog 注册的 Agent Type；默认 Profile 必须属于对应 Agent，且可用于新建对话。
- `native` 由原生 CLI 管理账号和配置；`provider` 必须绑定存在、可用且协议兼容的 Provider。无效绑定不得悄悄回退到用户原生账号。
- 同一 Provider 可以有多个 Profile。一个 Profile 只选择一个 Provider；如果同一服务有多个 API Key，第一版用多个 Provider 记录表示，不额外引入 Credential 实体。
- 认证信息和运行时环境只由后台服务持有。Profile API 和 Service Snapshot 应提供不含凭据的 View；禁止把 API Key、OAuth Token 或含秘密的原始环境变量同步给窗口、手机或 MCP。
- Profile Store 使用版本化 JSON 和原子写入，私有文件权限沿用现有 fsutil/appdir 机制；编辑失败不覆盖原配置。

### 4.2 配置示例

建议与现有 `provider` 存储统一在 `appdir.Dir()` 下组织（例如 `appdir.Dir()/profiles.json` 与 `appdir.Dir()/profiles/<id>/home/`，同时保留 `appdir.Dir()/providers/providers.json` 及运行期生成的设置文件）。示例中的 Agent ID 应以实际 catalog 常量为准：

```json
{
  "version": 1,
  "defaults": {
    "codex": "codex-personal",
    "claude": "claude-max"
  },
  "profiles": [
    {
      "id": "codex-personal",
      "name": "Personal",
      "agent": "codex",
      "authMode": "native",
      "enabled": true
    },
    {
      "id": "codex-work",
      "name": "Work",
      "agent": "codex",
      "authMode": "native",
      "enabled": true
    },
    {
      "id": "codex-api",
      "name": "Custom API",
      "agent": "codex",
      "authMode": "provider",
      "providerId": "custom-provider",
      "enabled": true
    },
    {
      "id": "claude-max",
      "name": "Max",
      "agent": "claude",
      "authMode": "native",
      "enabled": true
    }
  ]
}
```

空 `ConfigDir` 的语义必须明确：Legacy Profile 继承原有 CLI 环境；新增 Profile 默认使用由其稳定 ID 推导的 Miya 独立目录，不能把两个新增 Profile 都解析到原生默认目录。

### 4.3 配置目录与凭据隔离

建议结构（具体根目录由现有 `appdir.Dir()` 决定）：

```text
<appdir>/
├── profiles.json
├── profiles/
│   ├── codex-work/
│   │   └── home/
│   ├── codex-api/
│   │   └── home/
│   ├── claude-work/
│   │   └── home/
│   └── pi-custom/
│       └── home/
└── providers/
    └── providers.json
```

| Agent | 原生目录隔离参数 | 运行时策略 |
| --- | --- | --- |
| Codex | `CODEX_HOME` | 每个 Profile 独立 app-server。 |
| Claude Code | `CLAUDE_CONFIG_DIR` | 每个会话进程使用其 Profile 配置。 |
| Pi | `PI_CODING_AGENT_DIR` | 每个会话进程使用其 Profile 配置。 |
| Antigravity | `ANTIGRAVITY_GEMINI_DIR` | 独立进程；须验证系统凭据隔离后再开放多官方账号。 |

默认 Legacy Profile 保留当前原生目录和已有登录；新增 Profile 不自动复制 OAuth 凭据，通过目标原生 CLI 独立完成登录。自定义目录须检查解析后的实际路径（包括符号链接及 WSL 路径），避免两个声称独立的 Profile 使用同一凭据目录。

系统 Keychain、Credential Manager、Secret Service 可能使用固定凭据标识。独立目录不等于凭据隔离；登录、退出、重置和并行请求须实际验证。未验证的 Agent/平台组合应显示能力限制。

启动环境由服务端生成一份确定的快照：继承允许的基础环境、解析用户命令与 Env、注入 Profile 配置目录及认证配置、应用会话模型参数。必须明确冲突优先级并去除重复环境变量；不得通过进程级 `os.Setenv` 临时切换账号。Provider 模式须防止原生凭据或其他 Profile 的密钥意外参与请求。用户自定义启动命令不是沙箱，Profile 是执行身份与配置隔离，不承诺阻止用户脚本访问本机其他文件。

## 5. Runtime 层

### 5.1 Codex：从单 Client 迁移到 Runtime Manager

当前 `c.Client`、`c.Connecting`、`c.connectionID`、`c.connectionCancel` 是单实例。建议将连接状态下沉到 Profile Runtime：

```go
type CodexRuntime struct {
    ProfileID  string
    Client     *codex.Client
    Connecting bool
    Generation uint64
    Cancel     context.CancelFunc
    Models     []codex.Model
    // 还包括 Ready、Status、Quota、AppliedLaunch、Stale 等状态
}

type RuntimeManager struct {
    Codex map[string]*CodexRuntime // ProfileID -> Runtime
}
```

```mermaid
flowchart TD
    C[Controller / Service Host] --> M[Runtime Manager]
    M --> P[Personal app-server]
    M --> W[Work app-server]
    M --> A[Custom API app-server]
    P --> P1[独立 CODEX_HOME / Client / Models / Quota]
    W --> W1[独立 CODEX_HOME / Client / Models / Quota]
    A --> A1[独立 CODEX_HOME / Client / Models / Quota]
```

每个 Runtime 持有自身 Client、连接 generation、取消上下文、模型列表、登录和配额状态、launch snapshot。可按需启动（Lazy Start），无需 Miya 启动时一次性启动全部 app-server；历史列表刷新也应按 Profile 连接/加载策略进行。

- 将 `Connect`、`loadThreadList`、`loadModels`、`Handle`、连接断开、重试、关闭、重置 session 等操作改为目标 Runtime 作用域。
- 修改一个 Profile 或其 Provider 的启动配置时，仅受影响的 Runtime 标记 stale；**忙碌检查必须按目标 `ProfileID` 筛选运行中的 Turn**，仅在对应 Profile 最后一个相关 Turn 结束后安全重启，不切断运行中 Turn，不影响其他 Profile。
- 并发启动应去重，迟到回调必须同时校验 `ProfileID`、Client 指针和 `Generation`；旧连接的断开不得清空其他 Profile 的审批、状态或会话。
- Native RPC 请求 ID 只在所属连接内有意义；审批、Goal、事件、取消、恢复和错误回调的路由键至少包含 `ProfileID` + `Generation` + 原生 `SessionID`/`RequestID`，防止同名 session 或请求 ID 串线。
- Runtime Manager 由后台服务/Controller executor 所有，窗口只镜像状态；不要新增进程级可变全局 registry。
- CLI 安装、升级仍以实际二进制及执行环境为单位；共享二进制不代表共享账号。

### 5.2 Claude Code / Pi

现有 `ClaudeRuns map[int]*claude.Client` 和 `Pi.Runs map[int]*pinative.Client` 已按 Thread 管理运行进程，可保留以 Miya 本地唯一 Thread ID 为键的结构，但创建进程前须解析 Thread 所属 Profile，使用不可变启动快照。

Claude Code：

- 将 Host Snapshot、命令解析、模型、Effort、slash command 缓存和登录状态改为 Profile 作用域。
- 消除 transcript package 全局 `ConfigOverride`，显式传递配置目录；历史发现、读取、恢复、Fork、Archive、Delete、Rewind 等都使用原始 Profile 的目录。
- `provider.ClaudeArgs` 生成的 settings 文件按 Profile 及配置版本隔离，避免同一 Provider 被多个 Profile 使用时文件互相覆盖；私有权限，不把凭据放在命令行参数中。
- 旧配置或 settings 解析失败必须报告错误；不要无提示退回另一个 Provider 或原生账号。

Pi：

- 每个 Profile 独立管理启动参数、目录、模型、Provider 注册及运行进程。
- 当前 `piProvider()` 隐式从 Claude 的全局参数读取 Provider。多 Profile 后，原生 Pi 模式使用自己的配置；若继续支持复用 Claude Provider，须通过显式的目标 Claude Profile 引用，并验证该引用的类型及可用性。当被引用的 Claude Profile 被禁用或归档时，显式报错并在 UI/状态中给出清晰原因，不静默切回其他账号或 Provider。Legacy Profile 的现有行为需兼容。
- 不允许切换 Claude 默认 Profile 后悄悄改变现存 Pi Profile 的认证身份。

### 5.3 Antigravity

现有 Antigravity 支持读取独立 Gemini 配置目录，但账号探测还有平台凭据存储依赖，不能直接视为多账号已支持。先完成 Profile 结构和路由适配，再验证登录、退出、配额查询及并行进程是否确实对应各自账号。仅对已验证的平台和原生能力开放功能。当前 provider 包不包含 Antigravity 的自定义 Provider 协议支持，不凭 Profile 抽象虚构其兼容性。

## 6. Thread、Adapter 与会话身份

### 6.1 持久绑定

在现有数据结构中增加 ProfileID：

```go
type Thread struct {
    Agent     string
    ProfileID string `json:"profileId,omitempty"`
    ServerID  string
    // Existing fields...
}

type SendRequest struct {
    ThreadID  int
    Agent     string
    ProfileID string `json:"profileId,omitempty"`
    // Existing fields...
}
```

新建 Thread 时解析明确的 Profile（没有明确选择时使用对应 Agent 的默认 Profile），在首次发起原生会话或执行前持久化绑定。已有 Thread 的 ProfileID 为唯一执行身份，不能由请求参数或全局默认 Profile 覆盖。请求中的 Agent 类型与 Profile 不一致时拒绝执行。

| 操作 | 行为 |
| --- | --- |
| 新建对话 | 使用显式选择的 Profile；兼容旧调用按 Agent 选择默认 Profile。 |
| 继续对话 / Resume / Retry / Queue | 使用 Thread 原来绑定的 Profile。 |
| 切换默认 Profile | 仅影响未来新建且没有显式指定 Profile 的对话。 |
| 修改 Model / Effort | 支持对话内覆盖，按所属 Profile 模型列表校验。 |
| 切换账号或 Provider | 新建对话或显式 Handoff，不直接改写已有 Thread 的执行身份。 |
| Profile 不存在、已禁用或不可用 | 保留历史并提示错误；禁止自动使用其他账号或 Provider。 |
| Profile 归档 | 不再用于新建对话；保留历史、身份及配置目录，恢复后可继续执行。 |

已有对话的 Composer 显示所属 Profile；新建对话开放 Profile 选择。发送队列和后台任务必须冻结实际身份，不在执行时重新解析用户刚切换的默认账号。

### 6.2 Adapter 路由

保留 Agent Type 对能力及 Adapter 实现的定义，新增 Profile 级解析和路由。示意：

```go
// 新入口应能显式返回 Profile 不存在或不可用的错误。
func (c *Controller) BackendForProfile(profileID string) (agent.Adapter, error)

// 通过 Thread 的固定 Profile 解析目标，旧 Thread 通过迁移身份解析。
func (c *Controller) BackendOf(t model.Thread) (agent.Adapter, error)
```

实现时可按现有接口设计采用显式错误或受控不可用 Adapter，但不允许无效 Profile 默默回退到第一个 Agent。Adapter Host 持有 Profile 身份，Snapshot、Discover、Ready、Open、Send、Stop、Archive、Delete、Suspend、Reply、Rewind、Steer、RunCommand 都在对应身份下执行。现有按 Agent 类型的入口可保留为只用于类型能力/新建时默认解析的兼容层，不能用于已有会话路由。

优先审查 `Submit` / `SubmitExpanded`、`BackendOf`、`BackendFor`、`CurrentBackend`、原生 Adapter Send、/goal、/fork、/aside、Handoff、后台重试和自动恢复的所有创建/执行路径。

### 6.3 ThreadRef 与原生身份

当前 `ThreadRef` 使用 Source + Backend + SessionID 标识会话。新增 ProfileID：

```go
type ThreadRef struct {
    Source    string `json:"source"`
    Backend   string `json:"backend"`
    ProfileID string `json:"profileId,omitempty"`
    SessionID string `json:"sessionId"`
}
```

新 URI 示意：`miya://source/thread/codex/codex-work/session-id`（4 段路径：`<backend>/<profileId>/<sessionId>`）。

旧 URI：`miya://source/thread/codex/session-id`（3 段路径：`<backend>/<sessionId>`），继续解析到迁移时确定的固定 Legacy Profile，而非当前默认 Profile。实际 Source 沿用已有安装身份校验规则；`sessionId` 若包含 `/` 或特殊字符，应先使用规范编码（如 `url.PathEscape`）再拼接路径段，解析时先按 `miya://<source>/thread/` 剥离前缀，再明确区分 3 段与 4 段形态并反转义 `sessionId`，避免把含转义或斜杠的 `sessionId` 误拆为 `profileId`。

History、ProjectCache、Runtime Tracker、Approval、Native Event、ThreadRef 查找、Handoff、Delegation、Waiting/Unread、状态卡和远程接口中使用原生 SessionID 或 RequestID 的位置均须审查。原生会话身份至少包含 Source、Agent、ProfileID、SessionID；原生请求还需包含连接 generation 等上下文。不可仅凭裸 SessionID 查找会话，防止同名 session 或请求 ID 导致历史、审批和事件串线。旧引用在迁移期需要规范化，避免同一会话出现两种逻辑身份。

## 7. Provider 管理

Provider 继续管理 API Key、多个协议 Endpoint 和 Models。复用 `provider.EndpointFor`、`provider.Supports`、`provider.FetchModels` 及现有各 Agent 的 launch 注入能力。兼容矩阵由当前 provider package 决定：

| Agent | 当前兼容协议 |
| --- | --- |
| Codex | Responses |
| Claude Code | Anthropic Messages |
| Pi | Anthropic Messages、Responses、Chat Completions |
| Antigravity | 当前无通用自定义 Provider 接入 |

配置关系改为：

```text
旧：Provider -> 启用哪些 Agent（每 Agent 只能选一个）
新：Profile -> 选择一个兼容 Provider
```

例如一个 Custom Provider 同时提供 Responses、Anthropic 和 Chat Completions，三个不同 Agent 的 Profile 都可引用它。Provider 设置页只管理服务与引用关系，不再持有全局 Agent 启用开关。模型选择由 Profile 对应的实际 Provider/原生 CLI 决定，不能让一个 Profile 的模型缓存覆盖另一个。

Codex 当前为历史会话恢复向 app-server 注册所有兼容 Provider 表并注入全部 Key。新增 Runtime 默认仅注入当前 Profile 所需 Provider；对 Legacy 历史会话保留必要的原生 Provider ID 与配置，依据明确的历史依赖进行兼容，不能因缺少 Provider 表就把旧会话切换到其他服务。

编辑 Provider 时识别所有引用该 Provider 的 Profile，只使这些 Runtime 失效（按各 Profile 自身忙碌状态安全重启，不切断运行中 Turn）；轮换同一身份的 Key 与改换另一 Provider/账号是不同操作，后者应创建新 Profile。删除仍被引用的 Provider 应阻止或要求先显式解除/归档引用，不可静默切回官方账号。

## 8. UI / UX 设计

### 8.1 Agents 设置

按 Agent 类型分组展示 Profile，而不是为每个账号创建新的 Agent Type。

```text
Agents
  Codex                            3 Profiles
    Personal    ChatGPT Plus         [默认]
    Work        ChatGPT Pro
    Custom API  Custom Provider
    [+ Add Profile]

  Claude Code                      2 Profiles
    Max         Claude Max          [默认]
    Custom API  Custom Provider
    [+ Add Profile]

  Pi                               1 Profile
    Default     Native              [默认]
    [+ Add Profile]

  Antigravity
    Default     Native
```

示例名称、账号订阅和模型均为界面示意，不是实际账号信息。

Profile 详情包含：显示名称、启用状态、认证方式（原生账号/自定义 Provider）、登录或连接状态、Provider、配置目录、启动命令、环境变量、默认 Model/Effort、设为默认、重连、归档等操作。原生账号显示对应身份和配额（可获取时），Provider 模式显示连接测试和模型列表，不展示其他 Profile 的凭据。

新增流程：选择 Agent -> 命名 Profile -> 选择认证方式 -> 独立原生登录或选择兼容 Provider -> 配置模型 -> 保存。高级配置如路径、命令、Env 可折叠；默认目录自动生成。

### 8.2 Chat Composer

```text
New conversation
┌─────────────────────────────────────────────┐
│ Ask anything...                             │
│                                             │
│ [+]  [Codex · Work ▾]  [Model ▾] [Effort ▾] ↑ │
└─────────────────────────────────────────────┘
```

新建对话选择器显示 Agent 图标、Profile 名称、认证来源及可用状态，并按 Agent Type 分组。模型和推理等级随选中的 Profile 更新。已有对话显示绑定的 Profile，禁止直接切换账号或 Provider；提供新建对话或 Handoff 入口。Profile 不可用时显示原因及修复入口，不隐式跳到其他账号。

### 8.3 Providers 设置

保留现有 Provider 编辑、协议 Endpoint、模型拉取、Key Hint 等能力。展示被哪些 Profile 引用，不再通过 Provider 页的 Agent 开关改变全局执行身份。Profile 和 Provider 的删除、禁用、归档应说明受影响的会话和后台任务。

## 9. 关联模块与协议

| 模块 | 调整方案 |
| --- | --- |
| Account Login | Request、State、Flow 绑定 ProfileID；登录、退出、取消、重置、状态查询均在同一目标 Runtime/目录执行。 |
| Quota / Balance | 按 Profile 查询和缓存，按实际账号/Provider 展示；不把一个账号的额度覆盖其他账号。 |
| Model Catalog | 独立获取和缓存各 Profile 的模型、能力、推理等级。 |
| Automation | 创建或修改时绑定目标 Profile；定时执行、重试和无人值守使用持久绑定。 |
| Delegation | 选择目标 Profile；执行记录、父子 ThreadRef、结果与审批携带实际身份。 |
| Memory | 显式配置用于记忆提取的 Profile；保持现有记忆范围、授权和隐私约束。 |
| Translation | 显式选择执行 Profile，避免全局 Claude 配置变更导致意外付费。 |
| Bot | 为 Bot 固定执行 Profile；不随聊天默认账号切换。 |
| Mobile / Remote / Service | 同步 Profile View、能力、状态与选择；新增操作传递 ProfileID；不向客户端同步凭据。 |
| MCP | `list_agents` 保留 Agent 类型并增加 Profiles；创建对话等接口支持 `profile_id`，已有会话始终以其绑定为准。 |
| CLI Update | 仍按 Agent 及实际 CLI 安装位置/执行环境管理，升级或切换环境时安全协调受影响 Runtime。 |

特别审查当前直接使用 `c.claudeCLI()` 的 Memory、Automation、Translation 调用路径，以及账户源、Phone Quota、Service Snapshot 和 Mirror、后台恢复及远程审批。旧客户端不认识 Profile 时，应仍可操作兼容的默认入口，但不能允许其绕过已有 Thread 的 Profile 绑定。必要时增加能力标志并提示客户端升级。

## 10. 兼容与迁移

### 10.1 默认 Legacy Profile

升级时为已有每种 Agent 创建稳定的 Legacy ID：

```text
codex-default
claude-default
pi-default
antigravity-default
```

实际 ID 规则以实现为准，确定后不可因用户修改默认 Profile 或显示名称而改变。

迁移现有 Agent 启用状态、启动 Command、Env、原生配置目录、Model、Effort 和 `provider.Config.Use` 中的 Provider 选择到对应 Profile。保留原有 CLI 配置及登录状态，不要求重新登录或复制历史数据。保持现有 Provider ID、Endpoint 和模型 ID。

迁移过程须幂等、版本化、失败可恢复。先保存新配置与 Legacy 映射，再切换读写入口；失败时不破坏旧配置。已有 Thread 缺少 ProfileID 时绑定其固定 Legacy Profile，旧 ThreadRef 与 Automation/Bot 等旧配置也按 Legacy 映射解析，而不是按新默认 Profile 解析。对旧格式的读取兼容与旧配置写入停止的时点需要明确，避免双写导致状态分叉。

### 10.2 历史 Provider 归属

现有系统允许同一 Agent 随时间切换 Provider，因此历史会话可能使用过多个 Provider。仅凭迁移时的全局选择，无法确定所有历史会话的真实认证归属。

Codex 尽量依据原生会话记录中的 Provider ID 恢复原有路径和必要配置表；归属不可确定时保留原有访问路径或标记需要人工确认。不得虚构历史归属、无提示更换账号、复制 OAuth Token 或把历史请求发送到新的第三方服务。历史记录可读取不意味着可使用任意账号继续原生会话。

### 10.3 Profile 生命周期

被历史 Thread 或后台任务引用的 Profile 不应被直接删除；优先归档，保留配置目录和稳定身份。归档后仍可查看历史，恢复启用后才允许执行。已使用的 Profile 不应直接替换为另一个账号或 Provider；通过新增 Profile 与显式 Handoff 完成身份变更。

对于共享 Provider 的密钥轮换、默认模型、名称等非身份性变更，可以安全应用到受影响 Profile，但不得让正在运行的 Turn 切换启动配置。删除配置目录、注销账号等破坏性操作应单独确认，明确作用范围。

## 11. 实施顺序

| 阶段 | 工作内容 | 完成标准 | 复杂度 |
| --- | --- | --- | --- |
| 1. Profile 数据模型与兼容层 | Profile Store、Resolver、View、固定 Legacy 迁移、Thread/ProfileID、ThreadRef 兼容及基本路由。暂时保持每种 Agent 只有一个可执行 Profile。 | 升级无感；原有单账号功能与测试通过；身份缺失或错误不会回退。 | 中 |
| 2. Claude Code / Pi 多 Profile | 启动环境、原生账号、Provider 注入、进程配置、历史读取、缓存与登录隔离。 | 同 Agent 两 Profile 独立并行，历史与配置不串线。 | 中 |
| 3. Codex 多 Runtime | 拆分 Client、连接 generation、事件、模型、Quota、审批及历史路由。 | 同时运行多个 Codex Profile；单实例变更、断线或重启不影响其他 Profile。 | 高 |
| 4. UI 与关联模块 | Agents/Providers 设置、Composer、Service/Mobile/MCP、Automation、Delegation、Memory、Translation、Bot。 | 所有创建与后台任务持久绑定实际 Profile；客户端仅获取无凭据 View。 | 中高 |
| 5. Antigravity 与平台兼容 | 验证系统凭据、WSL、历史恢复、旧客户端及多进程隔离；完善能力标记和错误提示。 | 仅开放已验证组合；端到端隔离与回归验收通过。 | 中高 |

按阶段提交可验证的小改动；不建议同时重写 Provider、Controller 和全部 Adapter。Profile 基础身份必须先于并行运行开放，避免产生无法追溯归属的新会话。

## 12. 测试与验收

### 12.1 单元 / 集成测试

- Profile Store 的读写、默认映射、ID 与路径校验、归档、无效 Provider、协议兼容、幂等迁移；损坏或写入失败不破坏原配置。
- 旧 Thread、旧 URI、旧 Provider 绑定及旧客户端请求兼容；切换默认后既有会话仍命中同一 Profile。
- 同一 Agent 两个 Profile 同时发送消息，确认进程环境、配置目录、模型、请求目标和凭据选择一致且独立。
- 使用测试 Provider 和假 CLI 验证 Provider 注入、原生凭据冲突、不同配置文件不互相覆盖；不得将真实凭据写入测试日志。
- Codex 两个 app-server 返回相同 Native RequestID/SessionID 时，审批、历史、事件、停止和回复仍准确路由。断线、旧 generation 回调、连接重试和 stale 重启不影响其他 Profile。
- Claude / Pi 的发现、打开、恢复、Fork、Archive、Delete、Rewind 等历史操作只访问目标 Profile。
- 登录、退出、重置、账号状态和配额独立；认证失败时明确报错，绝不自动请求其他账号/Provider。
- Service Snapshot、Mobile、MCP、日志与错误响应不泄露 API Key、OAuth Token、含秘密的环境变量；自动化和委派保留创建时绑定。
- Provider 编辑、Key 轮换、删除引用处理；历史 Provider 不可用时保留错误状态与原有路径。
- UI 新建对话选择 Profile、默认切换、模型/推理等级联动、已绑定对话禁用身份切换及归档提示。

### 12.2 真实 CLI 验证

在独立测试目录和授权测试账号中验证：

| 验收场景 | 预期结果 |
| --- | --- |
| 官方账号 A 和 B 分别登录并同时运行 | 两个 Profile 各自识别正确身份；互不覆盖登录状态。 |
| 官方订阅与自定义 API 并行 | 请求分别到达预期服务，使用对应凭据和模型。 |
| 切换默认 Profile | 已有对话、队列、后台任务不改变账号和 Provider。 |
| 退出、重连或编辑一个 Profile | 仅影响目标 Profile，其他正在执行的任务不中断。 |
| 重启 Miya 后恢复历史 | 历史按原 Profile 正确发现、打开及继续。 |
| 一个 Profile 的认证或 Provider 失效 | 用户看到明确错误，不发生静默 fallback 或意外费用。 |
| macOS Keychain、Windows Credential Manager、Linux Secret Service、WSL | 验证目录与凭据实际隔离；不能验证的组合不开放。 |

构建和回归检查沿用仓库开发约定：

```sh
go vet ./...
go tool mygo i18n check
go test ./...
```

必要时执行相应平台的构建和真实 CLI 测试。隔离版可能共享原生默认 CLI 目录（见 [development.md](development.md)），因此验证多账号必须使用独立 Profile 目录，不在正式版与测试版同时打开同一原生会话。

## 13. 关键决策与待验证事项

- Profile 是稳定执行身份，而非临时 UI 选项。已有 Thread 不跟随当前默认身份变化。
- Provider、原生认证、模型选择及 Runtime 分离；同一 Agent Type 复用 Adapter 实现，不为每个账号新增 Agent 类型。
- 不允许错误身份回退、自动跨账号或跨 Provider 恢复；第一版不做账号池及自动轮询。
- 保留旧 CLI 原生配置和登录，旧会话使用固定 Legacy 身份；历史 Provider 无法确认时不推断。
- 以后台服务持有配置和凭据为原则，明确 Profile 并非操作系统安全沙箱。
- Codex Runtime 拆分是最大工程改动；Claude transcript 全局目录、Pi 隐式继承 Claude Provider、旧 ThreadRef、历史去重及 Native Approval 路由是关键风险点。
- Antigravity 及其他 CLI 的系统凭据隔离、实际原生版本参数兼容、WSL 路径行为必须通过真实运行验证；目前仅依据源码提出方案，尚无实际多账号测试结论。
- 数据结构、接口、文件命名及 UI 示例属于设计提案；实现以仓库现有 API、catalog ID 和平台约束为准。如实现中改变关键语义，应同步修订本文档。

## 14. 结论

采用 **Agent Type + Profile** 的统一架构，不另设全局 Account Switcher，也不只给 Thread 添加 ProviderID。这样既支持多个官方账号和多个自定义 Provider 同时运行，也为未来按明确授权增加账号池、配额感知调度等能力保留扩展点，同时维持现有 Agent Adapter 和 Provider 实现的复用性。
