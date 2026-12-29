# Miya MCP 瘦身与「薄网关 + Skill」演进方案

## 1. 背景与现状实测

Miya 的核心产品原则是 **所有桌面与后台能力都应支持 AI Agent 调用**。截至新增多窗格分屏工具（`layout_read` / `layout_control`）后，Miya MCP Server 共暴露 **41 个工具**。

按当前实际下发的 JSON Schema 与 `instructions` 字节数统计（不含新增 2 个布局工具前为 39 个工具、47,490 bytes；含布局工具后约 **49.5 KB，约 12k–14k tokens**）：

| 领域 / 工具组 | 工具数 | 约占字节数 | 占比 | 主要大头 |
| :--- | :---: | :---: | :---: | :--- |
| 自动化（`*_automation`, `report_result`, `follow_up`） | 6 | ~18.3 KB | **37%** | `create_automation`（7.6 KB）、`update_automation`（7.4 KB） |
| 协作委派（`*_task`, `list_agents`, `send_thread`, `delegate`） | 12 | ~9.4 KB | 19% | `start_task`（2.4 KB）、`send_thread`（1.5 KB）、`delegate`（1.4 KB） |
| 面板与分屏（`panel_*`, `layout_*`, `show/update/close_ui`） | 7 | ~6.9 KB | 14% | `panel_control`、`panel_read`、`layout_control`、`show_ui` |
| 记忆（`search_memory`, `remember`, `forget_memory`） | 3 | ~3.5 KB | 7% | `remember`（1.6 KB）、`search_memory`（1.4 KB） |
| 会话/状态/远控/Bot/配置等其余工具 | 13 | ~8.5 KB | 17% | `update_status`（1.7 KB）、`remote_work`（1.1 KB）、`request_desktop_control`（1.0 KB） |
| `instructions` 系统说明 | — | ~2.9 KB | 6% | [server.go](../internal/mcp/server.go) |
| **合计** | **41** | **~49.5 KB** | **100%** | 约 **12k–14k tokens** |

**核心痛点**：
- 对支持 MCP 懒加载的客户端（如 Antigravity CLI），首轮仅加载工具名列表，影响较小；
- 但对**全量加载 `tools/list`** 的客户端（Codex、Pi、未开启 Tool Search 的 Claude Code），这 49.5 KB 会在每轮对话常驻上下文，既挤压有效窗口，也提高工具误选率。

---

## 2. 为什么选择「薄 MCP 网关 + 受管 Skill」而不是纯 CLI

| 方案 | 常驻上下文 | Codex 离线沙箱 | 权限与身份校验 | 结论 |
| :--- | :--- | :--- | :--- | :--- |
| 纯 MCP（每功能独立重 Schema 工具） | 高（~13k tokens 且随功能线性膨胀） | 天然穿透 | 强（`CallerWithArguments` + 挂起审批） | 长期不可持续 |
| 纯 Skill + Shell CLI（`miya` 命令） | 极低（~50 tokens） | **撞墙**：离线沙箱无法直连本机 `service.sock`，每次都要提权审批 | 弱（混入 Bash 审批，无法区分安全只读操作） | 无法覆盖 Codex 与只读模式 |
| **薄 MCP 网关 + 受管 Skill / MCP Resource** | **低（目标 ≤ 3k tokens，降幅 75%+）** | **天然穿透** | **强（完整保留服务端鉴权与按动作审批）** | **Miya 最佳演进形态** |

Miya 在 `miya-ui`（[openui/skill.go](../internal/openui/skill.go)、[openui/guide.go](../internal/openui/guide.go) 与 MCP Resource `miya://openui/guide`）已经验证过这一模式：
- **执行通道走 MCP**：保留沙箱穿透、会话身份校验（[identity.go](../internal/mcp/service/identity.go)）与服务端按操作弹审批（[panel.go](../internal/mcp/service/panel.go)）。
- **知识与长参数说明下沉到 Skill / Resource**：详细枚举、组合规则、示例放在受管 `SKILL.md` 与 `miya://guide/*` 只读资源中，按需加载。

---

## 3. 目标工具面设计（41 → ~11 工具，目标 ≤ 12 KB）

### 3.1 保留独立直调的高频核心工具（7 个）
每轮高频、强交互或需阻塞等待的核心能力保持简洁独立的强类型入口：
1. `list_threads` / `read_thread` / `thread_status`（或收敛为 `threads_read`）
2. `start_task` / `wait_task` / `read_task`（核心多 Agent 委派闭环）
3. `show_ui`（含 `update_ui` / `close_ui` 可收敛为 `ui_page`）
4. `update_status`（状态卡）
5. `request_desktop_control`（高敏人工接管，保持独立显式入口与强审批边界）

### 3.2 按域收敛的 4 个薄网关工具 + 配套受管 Skill

每个网关工具只保留极轻顶层 Schema（`action` + `args` 对象，约 300–500 bytes），完整参数说明书放入受管 Skill 与只读 MCP Resource：

| 薄网关工具 | 合并覆盖的原有工具 | 配套 Skill / MCP Resource | 审批策略 |
| :--- | :--- | :--- | :--- |
| `miya_workspace`（可拆 `*_read` / `*_control` 两个极薄入口） | `layout_read`, `layout_control`, `panel_read`, `panel_control`, `list_projects`, `runtime_info` | `miya-workspace` / `miya://guide/workspace` | 读操作 & 布局排布免审批；`terminal_send` / `browser_click` / `browser_fill` 保持服务端 `AskUserScoped` |
| `miya_automation` | `list_automations`, `create_automation`, `update_automation`, `wake_automation`, `report_result`, `follow_up` | `miya-automation` / `miya://guide/automation` | 列表/汇报免审批；创建/修改/唤醒走服务端既有审批 |
| `miya_memory` | `search_memory`, `remember`, `forget_memory` | `miya-memory` / `miya://guide/memory` | 搜索免审批；写入/遗忘保持既有策略 |
| `miya_admin` | `agent_config_read`, `agent_config_update`, `list_bots`, `bot_rule`, `bot_memory_forget`, `remote_work`, 其余低频委派运维（`tell/cancel/resolve/watch/unwatch/list_tasks`, `send_thread`, `delegate`） | `miya-admin` / `miya://guide/admin` | 读操作免审批；修改配置、Bot 规则与远程执行保持既有审批 |

> **收益预估**：
> - `tools/list` 工具数量：**41 → ~11–13 个**；
> - `tools/list` + `instructions` 总字节：**~49.5 KB → ~9–12 KB（约 2.5k–3k tokens，压缩 75%+）**；
> - 未来 Miya 每新增一个桌面/后台功能，只需在对应网关增加 1 个 `action` 并更新对应 `SKILL.md` / Resource，**常驻上下文增量接近 0**。

---

## 4. 分阶段无损迁移路线

### Phase 1：零破坏快速瘦身（立即降 ~40%）
- 不改任何工具名，先压缩体积最大的 3 处：
  1. `create_automation` / `update_automation`（合计 15 KB）：精简重复的 `trigger` / `schedule` / `verdict` 字段描述，把完整示例迁至 `miya://guide/automation` 与受管 `miya-automation` Skill；
  2. `instructions`（2.9 KB）：保持前 250 字符的 `openui` / `show_ui` 指针（满足 [server_test.go](../internal/mcp/server_test.go) 契约），其余长段落精简为一行索引。
- **目标**：49.5 KB → ≤ 30 KB，所有既有客户端与测试零改动。

### Phase 2：上线薄网关 + 受管 Skill 统一分发（降到 ~10–12 KB）
- 复用 [openui/skill.go](../internal/openui/skill.go) 的 `EnsureSkillRoot` 机制，将受管 Skills（`miya-ui`, `miya-workspace`, `miya-automation`, `miya-memory`, `miya-admin`）统一物化到 `<appdir>/skills/`，并通过 Codex `skills/extraRoots/set` 及 Claude / Pi / Antigravity 技能发现自动注册；同步提供 `miya://guide/<domain>` MCP Resources 兜底。
- 在 [internal/mcp](../internal/mcp/server.go) 上线薄网关工具：
  - `tools/list` 仅暴露瘦身后的核心工具 + 薄网关；
  - `tools/call` 服务端兼容旧工具名别名（1–2 个版本过渡期），确保已有提示词或记忆中的旧工具名不会瞬间失效。
- 更新 [launch.go](../internal/mcp/config/launch.go) 的 `ReadOnlyTools` 与 [server_test.go](../internal/mcp/server_test.go) 的安全白名单校验。

### Phase 3：防膨胀自动化护栏
- 在 [server_test.go](../internal/mcp/server_test.go) 中增加两项 CI 预算断言：
  1. `tools/list` 序列化 JSON 总大小预算上限（如 `<= 15 KB`）；
  2. 单工具 Schema 上限（如 `<= 2 KB`），避免再次出现单个工具 7.5 KB 的膨胀。
- 将「新功能优先扩展已有域网关 `action` + 更新对应 Skill/Resource，而非新增顶级重 Schema 工具」写入团队开发约束。
