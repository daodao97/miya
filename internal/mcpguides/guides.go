// Package mcpguides holds progressive-disclosure documentation for Miya's
// thin MCP gateways. The same guides are served via MCP resources
// (miya://guide/*) and materialized as managed skills under <baseDir>/skills/.
package mcpguides

import "strings"

// SkillSpec describes a managed skill generated alongside miya-ui.
type SkillSpec struct {
	Name        string
	URI         string
	Title       string
	Description string
	Markdown    string
}

const (
	WorkspaceURI  = "miya://guide/workspace"
	AutomationURI = "miya://guide/automation"
	ManageURI     = "miya://guide/manage"
)

const WorkspaceGuideMarkdown = `# Miya Workspace & Read Reference

Use ` + "`miya_read`" + ` for auto-approved read-only inspection and ` + "`miya_workspace`" + ` for local desktop/conversation UI and reminders.

## ` + "`miya_read`" + ` (Read-Only Gateway)
Call ` + "`miya_read`" + ` with ` + "`{\"action\": \"<name>\", \"args\": {...}}`" + ` (` + "`args`" + ` may be omitted when empty).

- ` + "`list_agents`" + ` (` + "`{}`" + `): List available coding agents, profiles, models, and reasoning effort options.
- ` + "`list_tasks`" + ` (` + "`{limit?: 1..100, cursor?, state?: \"queued\"|\"starting\"|\"running\"|\"completed\"|\"failed\"|\"interrupted\"|\"needsAttention\"}`" + `): Page delegated tasks visible to this conversation, newest first.
- ` + "`list_projects`" + ` (` + "`{}`" + `): Registered projects with path, active/waiting counts, running state, and live Git branch/dirty/ahead/behind summary.
- ` + "`list_bots`" + ` (` + "`{}`" + `): Configured personal agents (Bots): id, name, agent, paused state, and purpose from SOUL.md.
- ` + "`list_automations`" + ` (` + "`{}`" + `): Scheduled and triggered automations: id, name, project, schedule, enabled state, and last run.
- ` + "`runtime_info`" + ` (` + "`{}`" + `): Verified background tasks, OS processes, and listening services for this conversation.
- ` + "`search_memory`" + ` (` + "`{query, alternates?: string[] (max 6), task_key?}`" + `): Keyword search across Miya's local project/user memories. Check current files and threads before treating historical facts as current.
- ` + "`agent_config_read`" + ` (` + "`{scope?: \"conversation\"|\"application\"}`" + `): Read effective model, reasoning effort, permission policy, and choices (default ` + "`conversation`" + `).
- ` + "`panel_read`" + ` (` + "`{action: \"list\"|\"terminal_read\"|\"browser_read\", panel?, selector?}`" + `): List right-hand panels, read terminal output, or read internal browser page/element text (untrusted data).
- ` + "`layout_read`" + ` (` + "`{}`" + `): Inspect desktop window split layout mode (` + "`single`" + `, ` + "`tiled`" + `, ` + "`delegation`" + `), active/zoomed pane IDs, and open panes.

## ` + "`miya_workspace`" + ` (Local UI & Follow-Up Gateway)
Call ` + "`miya_workspace`" + ` with ` + "`{\"action\": \"<name>\", \"args\": {...}}`" + `.

- ` + "`layout_control`" + `: Arrange desktop split panes (never edits files or runs commands):
  - ` + "`action`" + ` (required): ` + "`split_right`" + `, ` + "`split_down`" + `, ` + "`open_split`" + `, ` + "`delegation_layout`" + `, ` + "`grid`" + `, ` + "`focus`" + `, ` + "`swap`" + `, ` + "`zoom`" + `, ` + "`close`" + `, ` + "`single`" + `
  - ` + "`pane`" + ` (int >= 1), ` + "`target_pane`" + ` (int >= 1, for ` + "`swap`" + `), ` + "`thread`" + ` (` + "`miya://...`" + ` link), ` + "`threads`" + ` (up to 4 links for ` + "`delegation_layout`" + `), ` + "`rows`" + ` (1–3), ` + "`cols`" + ` (1–4), ` + "`ratio`" + ` (0.15–0.85), ` + "`zoom`" + ` (bool, omit to toggle).
- ` + "`update_ui`" + `: Update or poll an existing ` + "`show_ui`" + ` page by ` + "`id`" + `:
  - ` + "`id`" + ` (required), plus optional ` + "`title`" + `, ` + "`html`" + `, ` + "`path`" + `, ` + "`display`" + ` (` + "`inline`" + `|` + "`panel`" + `|` + "`fullscreen`" + `), ` + "`assets`" + `, ` + "`data`" + ` (64 KiB max), ` + "`waitForResponse`" + `, ` + "`waitForEvent`" + `, ` + "`after`" + ` (event cursor).
- ` + "`close_ui`" + ` (` + "`{id}`" + `): Close an open UI interaction and release any waiter.
- ` + "`follow_up`" + ` (` + "`{at, note}`" + `): Schedule a one-time reminder in this conversation (` + "`at`" + ` in RFC 3339 with timezone offset, max 30 days ahead, max 3 outstanding).
`

const automationGuideTemplate = `# Miya Automations Reference

Call ` + "`miya_automation`" + ` with ` + "`{\"action\": \"<name>\", \"args\": {...}}`" + `.
Use ` + "`miya_read`" + ` with ` + "`action: \"list_automations\"`" + ` to inspect existing automations first.

## Actions

### 1. ` + "`create_automation`" + `
Creates a scheduled or trigger-driven automation (Miya prompts the user to confirm in this conversation).
- Required: ` + "`name`" + ` (short name in user's language), ` + "`instructions`" + ` (first message each run sends; tell it to report nothing new when idle).
- Schedule / Triggers (give ` + "`schedule`" + `, ` + "`triggers`" + `, or both):
  - ` + "`schedule`" + `: 5-field local cron, e.g. ` + "`0 9 * * 1-5`" + `.
  - ` + "`triggers`" + `: array of trigger objects (` + "`kind`" + ` required):
    - ` + "`condition`" + `: ` + "`{kind:\"condition\", condition:{recipe?, params?, command?, when?:\"success\"|\"changed\"|\"line\", everyMinutes?, repeatHours?, emptyIsError?, silentHours?}}`" + `
      - ` + "`success`" + ` (default): exits 0 = met, 1 = not met, other = error; repeats after ` + "`repeatHours`" + ` (default 24).
      - ` + "`changed`" + `: wakes when stdout changes and passes stdout to the run.
      - ` + "`line`" + `: long-running command waking on each printed line (pair with ` + "`policy.queue: true`" + `).
      - Recipes (__RECIPE_DIR__): __RECIPE_HINTS__.
    - ` + "`ingress`" + `: ` + "`{kind:\"ingress\", match?: {\"dotted.path\":\"value\"}, contains?: \"text\"}`" + ` (shared webhook or ` + "`miya -wake <id>`" + `).
    - ` + "`file`" + `: ` + "`{kind:\"file\", path: \"...\"}`" + ` (file or directory change).
    - ` + "`after`" + `: ` + "`{kind:\"after\", after: \"<automation_id>\", results?: [\"passed\"|\"failed\"|\"interrupted\"]}`" + `.
    - ` + "`system`" + `: ` + "`{kind:\"system\", event: \"wake\"}`" + ` (computer wakes from sleep).
- ` + "`policy`" + `: ` + "`{queue?: bool, debounceSeconds?: int, cooldownMinutes?: int, maxPerDay?: int (default 24), gate?: <condition>}`" + `.
- Execution & Safety:
  - ` + "`project`" + `: optional registered project path (Bot conversations targeting another project).
  - ` + "`agent`" + ` / ` + "`profile_id`" + `: agent backend and optional profile from ` + "`miya_read(action=\"list_agents\")`" + `.
  - ` + "`check`" + `: optional shell check command after each round (exit 0 passes); ` + "`rounds`" + `: 1–5 (default 3 with check).
  - ` + "`worktree`" + `: run in isolated Git worktree branch; ` + "`recheck`" + `: re-run check in clean checkout before merge.
  - ` + "`access`" + `: ` + "`read`" + ` | ` + "`edit`" + ` (default) | ` + "`external`" + ` (outside actions reviewed by user) | ` + "`full`" + `.
  - ` + "`stallAfter`" + `: 0–10 consecutive identical runs before auto-pausing trigger wakes.
  - ` + "`notify`" + `: ` + "`attention`" + ` (default) | ` + "`always`" + ` | ` + "`never`" + ` (overrides ` + "`notifyEveryRun`" + `).

### 2. ` + "`update_automation`" + `
Required: ` + "`id`" + ` (from ` + "`list_automations`" + `). Accepts ` + "`enabled`" + ` (applies immediately without confirmation) and any ` + "`create_automation`" + ` field (other edits ask the user to confirm).

### 3. ` + "`wake_automation`" + `
Required: ` + "`id`" + ` (id or name). Optional: ` + "`data`" + ` (up to 4000 chars, untrusted context). Asks user to confirm before starting a run now.

### 4. Direct Tool: ` + "`report_result`" + `
Used ONLY inside an active Miya automation run before finishing (call ` + "`report_result`" + ` directly — auto-approved, not via ` + "`miya_automation`" + `; later calls replace earlier ones):
- Required: ` + "`summary`" + ` (1–2 sentences).
- Optional: ` + "`findings`" + ` (` + "`string[]`" + `), ` + "`metrics`" + ` (` + "`[{name, value, unit?, scope?, sample?}]`" + `), ` + "`artifacts`" + ` (` + "`string[]`" + `), ` + "`needs_user`" + ` (bool), ` + "`needs_acceptance`" + ` (bool), ` + "`user_action`" + ` (1-line action shown in Needs You; implies ` + "`needs_user`" + `), ` + "`coverage`" + ` (` + "`{expected, included, missing?}`" + `).
- Use ` + "`window`" + ` for the reporting interval (for example, ` + "`24h`" + `). Keep the window, units and metric scope consistent across runs. Include the sample size when known and list any missing sources and reasons in ` + "`coverage.missing`" + `.
- Set ` + "`outcome`" + ` to ` + "`normal`" + `, ` + "`recovered`" + `, ` + "`degraded`" + ` or ` + "`unknown`" + `. Use ` + "`unknown`" + ` for missing data. Report ` + "`user_outcome`" + ` (` + "`succeeded`" + `, ` + "`failed`" + ` or ` + "`unknown`" + `) separately from upstream errors. Only use ` + "`recovered`" + ` after verifying user success.
- Reuse a stable ` + "`incident_key`" + ` for consecutive reports of the same incident. Choose ` + "`severity`" + ` from ` + "`info`" + `, ` + "`warning`" + ` and ` + "`urgent`" + `. Repeated alerts are suppressed by default unless impact escalates. Use ` + "`urgent`" + ` for immediate attention.
- Use ` + "`needs_acceptance`" + ` when the completed result needs human acceptance in Work items. If the user must act, give a concrete ` + "`user_action`" + ` for notifications and the daily briefing.
`

const ManageGuideMarkdown = `# Miya Collaboration, Memory, Panels, Config, Bots & Remote Reference

Call ` + "`miya_manage`" + ` with ` + "`{\"action\": \"<name>\", \"args\": {...}}`" + `.

## Delegation Lifecycle
(Use direct tools ` + "`start_task`" + `, ` + "`wait_task`" + `, ` + "`read_task`" + ` for the main path; use ` + "`miya_manage`" + ` for follow-ups and lifecycle controls.)
- ` + "`start_task`" + ` inherits the caller's policy unless you specify ` + "`access`" + `. Offline ` + "`read`" + ` and ` + "`edit`" + ` refuse and report outside actions. ` + "`query`" + ` requires a backend with action review and permits local and online reads. Edits and external or production changes require one-time human approval. Only callers with full access may delegate ` + "`full`" + `.
- Declare the workspace-relative files or directories a worker will modify in ` + "`write_paths`" + `. Miya rejects overlapping declarations from concurrent writers in the same workspace.
- ` + "`tell_task`" + ` (` + "`{request_id, task_id, task, title?, notify?:\"none\"|\"on_finish\"}`" + `): Forward follow-up instructions or revisions to an existing delegated task's worker session.
- ` + "`send_thread`" + ` (` + "`{request_id, thread_id, task, title?, context?:\"none\"|\"caller_summary\", notify?, model?, effort?, previous_task_id?, profile_id?}`" + `): Submit work to an existing idle writable ` + "`miya://`" + ` conversation.
- ` + "`cancel_task`" + ` (` + "`{request_id, task_id}`" + `): Cancel a task's exact execution.
- ` + "`watch_task`" + ` / ` + "`unwatch_task`" + ` (` + "`{request_id, task_id}`" + `): Add or cancel a completion continuation notification.
- ` + "`resolve_task`" + ` (` + "`{request_id, task_id, action:\"recheck\"|\"abandon\", reason?}`" + `): Recheck an uncertain execution or abandon tracking with a reason.
- ` + "`delegate`" + ` (` + "`{task, agent?, profile_id?, model?, effort?, thread_id?, include_context?, wait_seconds?:0..1200}`" + `): Legacy synchronous handoff (waits up to 300s by default).

## Shared Local Memory
Search first with ` + "`miya_read(action=\"search_memory\", args={\"query\":\"...\"})`" + `.
- ` + "`remember`" + ` (` + "`{content, kind:\"preference\"|\"fact\"|\"progress\", quote, scope?:\"project\"|\"user\", id?, version?, task_key?, valid_until?, source_message_id?}`" + `): Save ONLY information the user explicitly asked to remember (with exact user ` + "`quote`" + ` evidence) or correct an exact ` + "`id`" + `+` + "`version`" + `. Does not edit AGENTS.md/CLAUDE.md.
- ` + "`forget_memory`" + ` (` + "`{id, version, scope?:\"project\"|\"user\"}`" + `): Forget an exact memory ID and version returned by ` + "`search_memory`" + `.

## Right-Hand Panels (Terminal & Internal Browser)
Inspect panel IDs first with ` + "`miya_read(action=\"panel_read\", args={\"action\":\"list\"})`" + `.
- ` + "`panel_control`" + ` (` + "`{action, panel?, kind?, expected_url?, url?, selector?, text?}`" + `):
  - ` + "`action`" + `: ` + "`open`" + ` (` + "`kind`" + `: ` + "`terminal`" + `|` + "`browser`" + `|` + "`files`" + `|` + "`review`" + `|` + "`runtime`" + `), ` + "`select`" + `, ` + "`close`" + `, ` + "`terminal_send`" + ` (` + "`text`" + `, include ` + "`\\r`" + ` for Enter), ` + "`browser_navigate`" + ` (` + "`url`" + `), ` + "`browser_reload`" + `, ` + "`browser_back`" + `, ` + "`browser_forward`" + `, ` + "`browser_click`" + ` (` + "`expected_url`" + `, ` + "`selector`" + `), ` + "`browser_fill`" + ` (` + "`expected_url`" + `, ` + "`selector`" + `, ` + "`text`" + `).

## Agent Configuration & Personal Bots
- ` + "`agent_config_update`" + ` (` + "`{model?, effort?, reset?}`" + `): Update this conversation's model/effort (use exact values from ` + "`miya_read(action=\"agent_config_read\")`" + `) or set ` + "`reset: true`" + ` alone.
- ` + "`bot_rule`" + ` (` + "`{action:\"list\"|\"add\"|\"remove\", rule?, selector?}`" + `): Manage standing preference rules in a Bot's ` + "`RULES.md`" + ` (Bot conversations only).
- ` + "`bot_memory_forget`" + ` (` + "`{fact}`" + `): Remove matching lines from a Bot's ` + "`MEMORY.md`" + ` with an Undo snapshot (Bot conversations only).

## Remote Paired Computer
- ` + "`remote_work`" + ` (` + "`{action:\"workspaces\"|\"projects\"|\"list\"|\"read\"|\"write\"|\"run\", workspace?, project?, path?, text?, argv?}`" + `): List paired computers (` + "`workspaces`" + `), list remote ` + "`projects`" + `, or ` + "`list`" + `/` + "`read`" + `/` + "`write`" + `/` + "`run`" + ` on a remote project (writes and commands require user confirmation).
`

// AutomationGuideMarkdown fills recipe directory and hints into the automation guide.
func AutomationGuideMarkdown(recipeDir, recipeHints string) string {
	dir := strings.TrimSpace(recipeDir)
	if dir == "" {
		dir = "~/.miya/recipes"
	}
	hints := strings.TrimSpace(recipeHints)
	if hints == "" {
		hints = "see recipe .json files in the recipes directory"
	}
	r := strings.NewReplacer("__RECIPE_DIR__", dir, "__RECIPE_HINTS__", hints)
	return r.Replace(automationGuideTemplate)
}

// ManagedSkills returns the progressive-disclosure gateway skills materialized
// alongside miya-ui under <baseDir>/skills/<name>/SKILL.md.
func ManagedSkills(recipeDir, recipeHints string) []SkillSpec {
	autoGuide := AutomationGuideMarkdown(recipeDir, recipeHints)
	return []SkillSpec{
		{
			Name:        "miya-workspace",
			URI:         WorkspaceURI,
			Title:       "Miya Workspace, Panels, Layout & Read-Only Gateway Guide",
			Description: "Inspect Miya agents, tasks, projects, bots, automations, runtime, memory, panels, and split-pane layout via miya_read, or arrange desktop split panes, update/close show_ui pages, and schedule follow_up reminders via miya_workspace.",
			Markdown: "---\nname: miya-workspace\ndescription: \"Inspect Miya agents, tasks, projects, bots, automations, runtime, memory, panels, and split-pane layout via `miya_read`, or arrange desktop split panes, update/close `show_ui` pages, and schedule `follow_up` reminders via `miya_workspace`.\"\n---\n\n" + WorkspaceGuideMarkdown,
		},
		{
			Name:        "miya-automation",
			URI:         AutomationURI,
			Title:       "Miya Automations, Triggers & Report Result Guide",
			Description: "Create, update, or wake Miya scheduled and event-triggered automations via miya_automation (cron schedules, condition/ingress/file/after/system triggers, wake policies, worktree checks) and report automation run results via direct report_result.",
			Markdown: "---\nname: miya-automation\ndescription: \"Create, update, or wake Miya scheduled and event-triggered automations via `miya_automation` (cron schedules, condition/ingress/file/after/system triggers, wake policies, worktree checks) and report automation run results via direct `report_result`.\"\n---\n\n" + autoGuide,
		},
		{
			Name:        "miya-manage",
			URI:         ManageURI,
			Title:       "Miya Delegation Lifecycle, Memory, Panels, Config, Bots & Remote Guide",
			Description: "Manage Miya delegated tasks (tell_task, send_thread, cancel_task, watch_task, unwatch_task, resolve_task, delegate), shared memories (remember, forget_memory), terminal/browser panels (panel_control), conversation model config (agent_config_update), Bot rules/memory (bot_rule, bot_memory_forget), and paired computers (remote_work) via miya_manage.",
			Markdown: "---\nname: miya-manage\ndescription: \"Manage Miya delegated tasks (`tell_task`, `send_thread`, `cancel_task`, `watch_task`, `unwatch_task`, `resolve_task`, `delegate`), shared memories (`remember`, `forget_memory`), terminal/browser panels (`panel_control`), conversation model config (`agent_config_update`), Bot rules/memory (`bot_rule`, `bot_memory_forget`), and paired computers (`remote_work`) via `miya_manage`.\"\n---\n\n" + ManageGuideMarkdown,
		},
	}
}
