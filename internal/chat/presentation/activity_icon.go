package presentation

import (
	"encoding/json"
	"path"
	"strings"

	"miya/internal/chat/model"
	"miya/internal/textutil"
)

// mcpServerApp maps external MCP server names to bundled brand app logos.
// Miya's own MCP server returns "" so its individual tools render with
// distinct semantic Tabler icons rather than all sharing one mark.
func mcpServerApp(server string) string {
	s := strings.ToLower(strings.TrimSpace(server))
	if s == "" || s == "miya" {
		return ""
	}
	switch {
	case s == "github" || strings.HasPrefix(s, "github-") || strings.HasPrefix(s, "github_"):
		return "github"
	case s == "gitlab" || strings.HasPrefix(s, "gitlab-") || strings.HasPrefix(s, "gitlab_"):
		return "gitlab"
	case s == "git" || strings.HasPrefix(s, "git-") || strings.HasPrefix(s, "git_"):
		return "git"
	case s == "docker" || s == "podman" || strings.HasPrefix(s, "docker-") || strings.HasPrefix(s, "docker_"):
		return "docker"
	case s == "kubernetes" || s == "k8s" || s == "helm" || strings.HasPrefix(s, "k8s-") || strings.HasPrefix(s, "kubernetes-"):
		return "kubernetes"
	case s == "figma" || strings.HasPrefix(s, "figma-") || strings.HasPrefix(s, "figma_"):
		return "figma"
	case s == "notion" || strings.HasPrefix(s, "notion-") || strings.HasPrefix(s, "notion_"):
		return "notion"
	case s == "linear" || strings.HasPrefix(s, "linear-") || strings.HasPrefix(s, "linear_"):
		return "linear"
	case s == "slack" || strings.HasPrefix(s, "slack-") || strings.HasPrefix(s, "slack_"):
		return "slack"
	case s == "cloudflare" || strings.HasPrefix(s, "cloudflare-") || strings.HasPrefix(s, "cloudflare_"):
		return "cloudflare"
	case s == "vercel" || strings.HasPrefix(s, "vercel-") || strings.HasPrefix(s, "vercel_"):
		return "vercel"
	case s == "supabase" || strings.HasPrefix(s, "supabase-") || strings.HasPrefix(s, "supabase_"):
		return "supabase"
	case s == "sentry" || strings.HasPrefix(s, "sentry-") || strings.HasPrefix(s, "sentry_"):
		return "sentry"
	case s == "aws" || strings.HasPrefix(s, "aws-") || strings.HasPrefix(s, "aws_"):
		return "aws"
	case s == "gcp" || s == "gcloud" || strings.HasPrefix(s, "gcp-") || strings.HasPrefix(s, "gcloud-"):
		return "gcloud"
	case s == "chrome" || s == "chrome-devtools" || s == "chrome_devtools" || s == "puppeteer" || s == "playwright" || s == "browser" || strings.Contains(s, "chrome"):
		return "chrome"
	case s == "postgres" || s == "postgresql" || s == "sqlite" || s == "mysql" || s == "mariadb" ||
		s == "mongodb" || s == "mongo" || s == "redis" || s == "duckdb" || s == "clickhouse" ||
		s == "neon" || s == "database" || s == "db" || s == "sql" ||
		strings.Contains(s, "postgres") || strings.Contains(s, "sqlite") || strings.Contains(s, "mysql"):
		return "database"
	case s == "python" || s == "jupyter":
		return "python"
	case s == "nodejs" || s == "node" || s == "npm":
		return "nodejs"
	case s == "xcode" || s == "swift":
		return "swift"
	case s == "apple" || s == "macos" || s == "apple-notes" || s == "finder":
		return "apple"
	}
	return ""
}

func isMCPTitle(title string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return false
	}
	for _, prefix := range []string{"MCP Tool ", "MCP tool ", "MCP tool: ", "MCP Tool: ", "Run mcp_", "mcp_", "mcp__"} {
		if strings.HasPrefix(t, prefix) {
			return true
		}
	}
	return false
}

func parseMCPTitle(title string) (server, tool string) {
	t := strings.TrimSpace(title)
	for _, prefix := range []string{"MCP tool: ", "MCP Tool: "} {
		if rest, ok := strings.CutPrefix(t, prefix); ok {
			if srv, name, cut := strings.Cut(rest, "/"); cut {
				return strings.TrimSpace(srv), strings.TrimSpace(name)
			}
			return "", strings.TrimSpace(rest)
		}
	}
	for _, prefix := range []string{"MCP Tool ", "MCP tool "} {
		if rest, ok := strings.CutPrefix(t, prefix); ok {
			rest = strings.TrimSpace(rest)
			if srv, name, cut := strings.Cut(rest, "/"); cut {
				return strings.TrimSpace(srv), strings.TrimSpace(name)
			}
			return "", rest
		}
	}
	for _, prefix := range []string{"Run mcp__", "mcp__"} {
		if rest, ok := strings.CutPrefix(t, prefix); ok {
			if srv, name, cut := strings.Cut(rest, "__"); cut {
				return strings.TrimSpace(srv), strings.TrimSpace(name)
			}
		}
	}
	for _, prefix := range []string{"Run mcp_", "mcp_"} {
		if rest, ok := strings.CutPrefix(t, prefix); ok {
			if srv, name, cut := strings.Cut(rest, "_"); cut {
				return strings.TrimSpace(srv), strings.TrimSpace(name)
			}
		}
	}
	return "", ""
}

func jsonActionField(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "{") {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return ""
	}
	if act, ok := obj["action"].(string); ok && strings.TrimSpace(act) != "" {
		return strings.TrimSpace(act)
	}
	if nested, ok := obj["Arguments"].(map[string]any); ok {
		if act, ok := nested["action"].(string); ok && strings.TrimSpace(act) != "" {
			return strings.TrimSpace(act)
		}
	}
	return ""
}

// mcpActivityIcon resolves a concrete Tabler icon name for an MCP tool call.
func mcpActivityIcon(m model.Message, title string) string {
	var tool, action string
	if call, ok := ToolCall(m); ok {
		tool = strings.TrimSpace(call.Name)
		action = jsonActionField(string(call.Arguments))
	}
	if tool == "" && m.Item != nil {
		tool = strings.TrimSpace(m.Item.Tool)
		if action == "" {
			action = jsonActionField(string(m.Item.Arguments))
		}
	}
	if tool == "" {
		_, tool = parseMCPTitle(title)
	}
	if action == "" {
		if m.Presentation != nil {
			action = jsonActionField(m.Presentation.Content)
		}
		if action == "" {
			action = jsonActionField(m.Content)
		}
	}

	toolLower := strings.ToLower(tool)
	actionLower := strings.ToLower(action)

	// Unwrap Miya thin gateways so each action gets its own specific icon.
	if actionLower != "" {
		switch toolLower {
		case "miya_read", "miya_workspace", "miya_automation", "miya_manage":
			if icon := miyaToolIcon(actionLower); icon != "" {
				return icon
			}
		}
	}
	if icon := miyaToolIcon(toolLower); icon != "" {
		return icon
	}
	if icon := genericToolVerbIcon(toolLower); icon != "" {
		return icon
	}
	return "plug"
}

func miyaToolIcon(name string) string {
	switch name {
	case "list_threads":
		return "messages"
	case "read_thread", "thread_status", "send_thread":
		return "message-circle"
	case "search_memory", "remember", "forget_memory", "bot_memory_forget":
		return "brain"
	case "list_projects":
		return "folder"
	case "list_bots", "bot_rule":
		return "robot"
	case "list_automations", "create_automation", "update_automation", "wake_automation", "miya_automation", "follow_up":
		return "clock"
	case "list_tasks", "update_status":
		return "list-check"
	case "start_task", "wait_task", "read_task", "tell_task", "cancel_task", "watch_task", "unwatch_task", "resolve_task", "delegate", "report_result":
		return "stack-2"
	case "runtime_info":
		return "server"
	case "layout_read", "layout_control", "miya_workspace":
		return "layout-sidebar"
	case "panel_read", "panel_control":
		return "layout-sidebar-right"
	case "show_ui", "update_ui", "close_ui", "list_agents":
		return "apps"
	case "request_desktop_control":
		return "device-desktop"
	case "remote_work":
		return "devices"
	case "agent_config_read", "agent_config_update", "miya_manage":
		return "settings"
	case "miya_read":
		return "eye"
	}
	return ""
}

func genericToolVerbIcon(tool string) string {
	if tool == "" {
		return ""
	}
	switch tool {
	case "read_resource", "list_resources":
		return "book"
	}
	parts := strings.FieldsFunc(tool, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || r == '/' || r == ' ' || r == ':'
	})
	has := func(words ...string) bool {
		for _, p := range parts {
			for _, w := range words {
				if p == w {
					return true
				}
			}
		}
		return false
	}
	switch {
	case has("resource", "resources", "doc", "docs", "guide", "wiki", "skill"):
		return "book"
	case has("search", "find", "grep", "query", "lookup"):
		return "search"
	case has("fetch", "http", "web", "url", "browse", "navigate", "crawl"):
		return "globe"
	case has("screenshot", "image", "photo", "picture"):
		return "photo"
	case has("delete", "remove", "drop", "trash", "purge"):
		return "trash-2"
	case has("write", "edit", "update", "create", "patch", "put", "save", "modify", "insert"):
		return "edit"
	case has("list", "ls", "dir", "tree", "folder"):
		return "folder"
	case has("read", "get", "view", "cat", "open", "show", "inspect"):
		return "file-text"
	case has("send", "post", "message", "messages", "chat", "comment", "reply", "notify", "thread", "threads"):
		return "message-circle"
	case has("memory", "remember", "recall"):
		return "brain"
	case has("schedule", "timer", "cron", "wait", "sleep"):
		return "clock"
	}
	return ""
}

// CommandIcon returns a concrete semantic Tabler icon for shell commands that
// do not have a brand app logo (e.g. find/rg/grep -> "search", ls/tree ->
// "folder", curl -> "globe", ssh/rsync -> "server", diff -> "file-diff").
func CommandIcon(cmd string) string {
	return commandIconDepth(cmd, 0)
}

func commandIconDepth(cmd string, depth int) string {
	if depth > 4 {
		return ""
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	sawMkdir := false
	for _, segment := range splitShellSegments(cmd) {
		stages := splitShellPipes(segment)
		if len(stages) == 0 {
			continue
		}
		firstTokens := tokenizeShell(stages[0])
		if len(firstTokens) == 0 {
			continue
		}
		if isSetupSegment(firstTokens) {
			if firstNonEnvExe(firstTokens) == "mkdir" {
				sawMkdir = true
			}
			continue
		}
		if icon := tokensSemanticIcon(firstTokens, depth); icon != "" {
			return icon
		}
		return ""
	}
	if sawMkdir {
		return "folder-plus"
	}
	return ""
}

func firstNonEnvExe(tokens []string) string {
	i := 0
	for i < len(tokens) && isEnvAssignment(tokens[i]) {
		i++
	}
	if i >= len(tokens) {
		return ""
	}
	return normalizeExe(tokens[i])
}

func tokensSemanticIcon(tokens []string, depth int) string {
	i := 0
	for step := 0; step < 10 && i < len(tokens); step++ {
		for i < len(tokens) && isEnvAssignment(tokens[i]) {
			i++
		}
		if i >= len(tokens) {
			return ""
		}
		exe := normalizeExe(tokens[i])
		if exe == "" {
			return ""
		}
		switch exe {
		case "env":
			i++
			for i < len(tokens) {
				tok := tokens[i]
				if tok == "--" {
					i++
					break
				}
				if tok == "-u" || tok == "-C" || tok == "-S" {
					i += 2
					continue
				}
				if strings.HasPrefix(tok, "-") || isEnvAssignment(tok) {
					i++
					continue
				}
				break
			}
			continue
		case "sudo", "doas":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				tok := tokens[i]
				if tok == "--" {
					i++
					break
				}
				if tok == "-u" || tok == "-g" || tok == "-C" || tok == "-p" {
					i += 2
					continue
				}
				i++
			}
			continue
		case "time", "command", "exec", "nohup", "builtin", "rtk":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				if tokens[i] == "--" {
					i++
					break
				}
				i++
			}
			continue
		case "nice", "ionice":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				tok := tokens[i]
				if tok == "-n" || tok == "-c" {
					i += 2
					continue
				}
				i++
			}
			continue
		case "timeout", "gtimeout":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				tok := tokens[i]
				if tok == "-s" || tok == "-k" {
					i += 2
					continue
				}
				i++
			}
			if i < len(tokens) {
				i++
			}
			continue
		case "xargs":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				tok := tokens[i]
				if tok == "--" {
					i++
					break
				}
				if tok == "-I" || tok == "-L" || tok == "-n" || tok == "-P" || tok == "-s" || tok == "-d" || tok == "-E" || tok == "-J" {
					i += 2
					continue
				}
				i++
			}
			continue
		case "bash", "zsh", "sh", "dash", "ash", "ksh", "fish":
			if script, ok := shellCommandArg(tokens[i+1:]); ok {
				return commandIconDepth(script, depth+1)
			}
			return ""
		}
		return matchCommandIcon(exe)
	}
	return ""
}

func matchCommandIcon(exe string) string {
	switch exe {
	case "find", "fd", "rg", "grep", "egrep", "fgrep", "ag", "ack", "locate", "which", "whereis":
		return "search"
	case "ls", "ll", "la", "tree", "eza", "exa", "dir":
		return "folder"
	case "mkdir":
		return "folder-plus"
	case "cat", "bat", "head", "tail", "less", "more", "wc", "stat", "file", "nl", "strings", "hexdump", "xxd", "od":
		return "file-text"
	case "diff", "colordiff", "delta", "patch", "cmp":
		return "file-diff"
	case "curl", "wget", "http", "xh", "ping", "dig", "nslookup", "host", "traceroute", "whois", "nc", "netcat", "telnet":
		return "globe"
	case "ssh", "scp", "sftp", "rsync", "mosh", "tailscale":
		return "server"
	case "tar", "zip", "unzip", "gzip", "gunzip", "bzip2", "xz", "zstd", "7z", "rar", "ditto":
		return "archive"
	case "rm", "rmdir", "trash":
		return "trash-2"
	case "sleep":
		return "clock"
	case "jq", "yq", "sed", "awk":
		return "code"
	}
	return ""
}

func isResourceTitle(title string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return false
	}
	for _, prefix := range []string{"Resource ", "Read resource ", "List resources ", "Run read_resource", "Run list_resources", "read_resource", "list_resources"} {
		if strings.HasPrefix(t, prefix) {
			return true
		}
	}
	return false
}

func stripFileTitlePrefix(title string) string {
	t := strings.TrimSpace(title)
	for _, prefix := range []string{"File ", "Read ", "Reading ", "读取 ", "Viewed ", "View "} {
		if rest, ok := strings.CutPrefix(t, prefix); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// fileReadIcon chooses a concrete Tabler file icon from a file's extension or
// well-known basename (code/config -> file-code, images -> photo, spreadsheets
// -> chart-bar, archives -> archive, text/docs/unknown -> file-text).
func fileReadIcon(filePath string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(filePath), "\\", "/")
	if norm == "" {
		return "file-text"
	}
	// Strip line-range suffixes like "foo.go:12-34" or "foo.go (L1-L20)".
	if idx := strings.IndexByte(norm, ' '); idx > 0 {
		norm = norm[:idx]
	}
	base := path.Base(strings.TrimRight(norm, "/"))
	switch strings.ToLower(base) {
	case "makefile", "gnumakefile", "dockerfile", "containerfile", "justfile",
		"gemfile", "podfile", "rakefile", "vagrantfile", "procfile",
		"go.mod", "go.sum", "cargo.toml", "cargo.lock", "package.json",
		"package-lock.json", "pnpm-lock.yaml", "tsconfig.json", ".gitignore",
		".gitattributes", ".editorconfig", ".env":
		return "file-code"
	}
	switch strings.ToLower(path.Ext(base)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".heic", ".ico", ".tiff":
		return "photo"
	case ".xlsx", ".xls", ".xlsm", ".xlsb", ".ods", ".csv", ".tsv", ".numbers", ".parquet":
		return "chart-bar"
	case ".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar", ".dmg", ".pkg", ".zst":
		return "archive"
	case ".go", ".py", ".pyw", ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs",
		".rs", ".swift", ".c", ".h", ".m", ".mm", ".cc", ".cpp", ".cxx", ".hpp", ".hh",
		".java", ".kt", ".kts", ".scala", ".rb", ".php", ".sh", ".bash", ".zsh", ".fish",
		".sql", ".json", ".jsonc", ".yaml", ".yml", ".toml", ".xml", ".plist",
		".html", ".htm", ".css", ".scss", ".sass", ".less", ".vue", ".svelte",
		".proto", ".graphql", ".gql", ".tf", ".hcl", ".cmake", ".mk", ".gradle",
		".lua", ".ex", ".exs", ".zig", ".nim", ".r", ".jl", ".ini", ".conf", ".cfg", ".env":
		return "file-code"
	default:
		return "file-text"
	}
}

func nativeToolTitleIcon(title string) string {
	t := strings.TrimSpace(title)
	if rest, ok := strings.CutPrefix(t, "Run "); ok {
		t = strings.TrimSpace(rest)
	}
	t = strings.TrimPrefix(t, "default_api:")
	lower := strings.ToLower(t)
	switch {
	case lower == "invoke_subagent" || lower == "define_subagent" || lower == "manage_subagents" || lower == "run_workflow" || strings.HasPrefix(lower, "subagent "):
		return "stack-2"
	case lower == "send_message" || lower == "ask_question":
		return "message-circle"
	case lower == "schedule" || lower == "manage_task":
		return "clock"
	case lower == "search_web":
		return "globe"
	}
	return ""
}

// refinePresentationIcon upgrades generic or legacy icons on presented
// messages (including historical Antigravity records) to concrete semantic
// Tabler icons while preserving explicit specialized icons.
func refinePresentationIcon(m model.Message, out model.MessagePresentation) string {
	icon := out.Icon
	switch icon {
	case "terminal":
		icon = "terminal-2"
	case "lightbulb":
		icon = "bulb"
	case "":
		icon = ActivityIcon(m)
	}

	kind := strings.ToLower(m.Kind)
	if kind == "reasoning" && (icon == "" || icon == "clock") {
		return "bulb"
	}

	// MCP tools should never show a generic terminal or chat bubble icon.
	if kind == "mcptoolcall" || kind == "dynamictoolcall" || isMCPTitle(out.Title) {
		if icon == "" || icon == "terminal-2" || icon == "message-circle" || icon == "plug" {
			return mcpActivityIcon(m, out.Title)
		}
		return icon
	}

	// MCP resources and guides get a book icon instead of generic file-text.
	if isResourceTitle(out.Title) {
		return "book"
	}

	// File edits / writes / deletes should never look like an empty blank file.
	if out.Action == "edit" || len(out.Changes) > 0 || kind == "filechange" {
		if icon == "" || icon == "file" || icon == "file-text" {
			lower := strings.ToLower(strings.TrimSpace(out.Title))
			if strings.HasPrefix(lower, "delete ") || strings.HasPrefix(lower, "deleted ") || strings.HasPrefix(lower, "remove ") {
				return "trash-2"
			}
			return "edit"
		}
		return icon
	}

	// File reads refine by extension (code/config, image, spreadsheet, archive).
	if out.Action == "read" && (icon == "" || icon == "file-text" || icon == "file") {
		filePath := ""
		if len(out.Paths) > 0 {
			filePath = out.Paths[0]
		}
		if filePath == "" {
			filePath = stripFileTitlePrefix(out.Title)
		}
		return fileReadIcon(filePath)
	}

	// Shell commands without a brand app logo refine by command verb.
	// Keep "terminal-2" when a brand app matches so ActivityApp still fires
	// even if Action is empty on historical records.
	if out.Action == "execute" || icon == "terminal-2" {
		if nativeIcon := nativeToolTitleIcon(out.Title); nativeIcon != "" {
			return nativeIcon
		}
		cmd := ""
		if m.Item != nil && m.Item.Command != "" {
			cmd = m.Item.Command
		}
		if cmd == "" {
			cmd = stripCommandTitlePrefix(out.Title)
		}
		if cmd != "" {
			if CommandApp(cmd) != "" {
				return icon
			}
			if cmdIcon := CommandIcon(cmd); cmdIcon != "" {
				return cmdIcon
			}
		}
		for _, raw := range []string{out.Content, m.Content} {
			if c := jsonCommandField(raw); c != "" {
				if CommandApp(c) != "" {
					return icon
				}
				if cmdIcon := CommandIcon(c); cmdIcon != "" {
					return cmdIcon
				}
			}
		}
	}

	if icon == "message-circle" || icon == "" {
		if nativeIcon := nativeToolTitleIcon(out.Title); nativeIcon != "" {
			return nativeIcon
		}
	}
	return textutil.FirstNonEmpty(icon, "message-circle")
}
