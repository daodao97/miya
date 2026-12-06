# Domain Design Decisions

Non-enforceable judgment calls and external-platform constraints that tests cannot infer on their own:

- **i18n**: Never pass user messages, agent replies, workspace/project names, page IDs, protocol fields, model IDs, or file paths to `tr(...)` or `locales.T(...)`.
- **Action review boundary**: Deterministic shell command classification for Claude Bash is a review filter, not a hard security boundary (Codex's offline sandbox provides stronger isolation). UI and docs must say "external actions require review", never promise "blocks all external actions".
- **Delegation workspaces**: Never auto-create Git worktrees or auto-merge for delegated tasks; dirty working trees make HEAD-based worktrees misleading. Shared-workspace concurrency is coordinated explicitly.
- **Shared memory**: Miya never auto-edits `AGENTS.md` or `CLAUDE.md`, and memory is never an authorization source. UI/tool copy must state honestly that "forget" only stops Miya storage and recall, not native CLI histories or external backups. Stay on JSON storage until a single scope reaches thousands of entries or >5 MB; any future vector index must be rebuildable and scope-filtered before Top-K.
- **Automations & external webhooks**: Tailcat public webhook relay extracts top-level JSON `message`/`text` (dropping sibling fields) and strips HTTP headers, so JSON-routed payloads should use fields like `payload` instead of `message`/`text` and cannot rely on `X-GitHub-Delivery`. Clean-checkout `recheck` lacks gitignored dependencies (`node_modules`, caches).
- **macOS remote desktop / VNC**: Do not reintroduce macOS VNC-5900 / noVNC-ARD (Remote Management overrides admin screen-sharing ACLs; Apple VNC drops failed auth without an RFB 3.8 reason; noVNC-ARD always picks security type 33). Never trust macOS TCC privacy toggles alone—verify live capture and input.
