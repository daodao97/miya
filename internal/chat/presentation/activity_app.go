package presentation

import (
	"encoding/json"
	"path"
	"strings"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
	"miya/locales"
)

// ActivityApp returns the brand/application icon ID (e.g. "python", "go",
// "nodejs", "git", "docker", "shell", "github", "figma") for an activity, or ""
// when the activity should use a semantic Tabler icon instead.
func ActivityApp(m model.Message, p model.MessagePresentation) string {
	kind := strings.ToLower(m.Kind)
	switch kind {
	case "mcptoolcall":
		if call, ok := ToolCall(m); ok {
			return mcpServerApp(call.Server)
		}
		return ""
	case "dynamictoolcall", "reasoning", "plan", "filechange", "diff", "websearch", "imageview", "imagegeneration", "handoff", "sleep":
		return ""
	case "commandexecution":
		if m.Item != nil && len(m.Item.CommandActions) > 0 && allReadOnlyCommandActions(m.Item) {
			return ""
		}
		if m.Item != nil && m.Item.Command != "" {
			if app := CommandApp(m.Item.Command); app != "" {
				return app
			}
		}
		return CommandApp(stripCommandTitlePrefix(p.Title))
	case "claudetool":
		if call, ok := ToolCall(m); ok {
			return mcpServerApp(call.Server)
		}
		name, input := chattext.ToolCall(m)
		if name != "Bash" {
			return ""
		}
		if cmd := chattext.InputString(input, "command"); cmd != "" {
			if app := CommandApp(cmd); app != "" {
				return app
			}
		}
		return CommandApp(stripCommandTitlePrefix(p.Title))
	}
	if server, _ := parseMCPTitle(p.Title); server != "" {
		return mcpServerApp(server)
	}
	if p.Action != "execute" && p.Icon != "terminal-2" {
		return ""
	}
	if isMCPTitle(p.Title) {
		return ""
	}
	if app := CommandApp(stripCommandTitlePrefix(p.Title)); app != "" {
		return app
	}
	for _, raw := range []string{p.Content, m.Content} {
		if cmd := jsonCommandField(raw); cmd != "" {
			if app := CommandApp(cmd); app != "" {
				return app
			}
		}
	}
	return ""
}

func allReadOnlyCommandActions(item *model.Activity) bool {
	for _, a := range item.CommandActions {
		switch a.Type {
		case "read", "search", "listFiles":
		default:
			return false
		}
	}
	return true
}

func stripCommandTitlePrefix(title string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		return ""
	}
	prefixes := []string{
		tr("Running "),
		tr("Ran "),
		tr("Failed · "),
		tr("Stopped · "),
		locales.TextIn("en", "Running "),
		locales.TextIn("en", "Ran "),
		locales.TextIn("en", "Failed · "),
		locales.TextIn("en", "Stopped · "),
		locales.TextIn("zh-Hans", "Running "),
		locales.TextIn("zh-Hans", "Ran "),
		locales.TextIn("zh-Hans", "Failed · "),
		locales.TextIn("zh-Hans", "Stopped · "),
		"Running ",
		"Ran ",
		"Run ",
		"Failed · ",
		"Stopped · ",
	}
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(t, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(t, prefix))
		}
	}
	return t
}

func jsonCommandField(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "{") {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return ""
	}
	for _, k := range []string{"CommandLine", "commandLine", "command", "cmd"} {
		if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// CommandApp identifies the primary program or runtime icon ID executed by a
// shell command line. It unwraps common shell wrappers (zsh -lc, env, sudo,
// timeout, cd ... &&) so users see the actual program running.
func CommandApp(cmd string) string {
	return commandAppDepth(cmd, 0)
}

func commandAppDepth(cmd string, depth int) string {
	if depth > 4 {
		return ""
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	fallbackShell := ""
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
			continue
		}
		if app := tokensApp(firstTokens, depth); app != "" {
			if app != "shell" {
				return app
			}
			fallbackShell = "shell"
			continue
		}
		// Handle piped inputs like `cat query.sql | psql` or `echo '...' | python3`,
		// and `find . -name '*.go' | xargs gofmt -w`.
		if len(stages) > 1 && isPipeFeeder(firstTokens) {
			for _, next := range stages[1:] {
				if app := tokensApp(tokenizeShell(next), depth); app != "" {
					if app != "shell" {
						return app
					}
					fallbackShell = "shell"
				}
			}
		}
	}
	return fallbackShell
}

func tokensApp(tokens []string, depth int) string {
	i := 0
	for step := 0; step < 10 && i < len(tokens); step++ {
		// Skip leading VAR=VALUE environment variable assignments.
		for i < len(tokens) && isEnvAssignment(tokens[i]) {
			i++
		}
		if i >= len(tokens) {
			return ""
		}
		rawTok := tokens[i]
		exe := normalizeExe(rawTok)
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
				i++ // skip duration argument
			}
			continue
		case "caffeinate":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				tok := tokens[i]
				if tok == "-t" || tok == "-w" {
					i += 2
					continue
				}
				i++
			}
			continue
		case "stdbuf":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				tok := tokens[i]
				if tok == "-i" || tok == "-o" || tok == "-e" {
					i += 2
					continue
				}
				i++
			}
			continue
		case "arch":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				if tokens[i] == "-arch" {
					i += 2
					continue
				}
				i++
			}
			continue
		case "watch":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				if tokens[i] == "-n" {
					i += 2
					continue
				}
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
		case "mise", "asdf", "rtx":
			if i+1 < len(tokens) && (tokens[i+1] == "exec" || tokens[i+1] == "x") {
				i += 2
				for i < len(tokens) && tokens[i] != "--" && (strings.HasPrefix(tokens[i], "-") || strings.Contains(tokens[i], "@")) {
					i++
				}
				if i < len(tokens) && tokens[i] == "--" {
					i++
				}
				continue
			}
			return ""
		case "direnv":
			if i+1 < len(tokens) && tokens[i+1] == "exec" && i+3 < len(tokens) {
				i += 3
				continue
			}
			return ""
		case "xcrun":
			rest := tokens[i+1:]
			j := 0
			for j < len(rest) && strings.HasPrefix(rest[j], "-") {
				if rest[j] == "--sdk" || rest[j] == "--toolchain" {
					j += 2
					continue
				}
				j++
			}
			if j < len(rest) {
				if inner := tokensApp(rest[j:], depth+1); inner != "" {
					return inner
				}
			}
			return "swift"
		case "bash", "zsh", "sh", "dash", "ash", "ksh", "fish":
			if script, ok := shellCommandArg(tokens[i+1:]); ok {
				if inner := commandAppDepth(script, depth+1); inner != "" {
					return inner
				}
			}
			return "shell"
		case "npx", "pnpx":
			rest := tokens[i+1:]
			j := 0
			for j < len(rest) && strings.HasPrefix(rest[j], "-") {
				if rest[j] == "-p" || rest[j] == "--package" {
					j += 2
					continue
				}
				j++
			}
			if j < len(rest) {
				if inner := matchExeName(normalizeExe(rest[j])); inner != "" {
					return inner
				}
			}
			return "nodejs"
		case "open":
			return openApp(tokens[i+1:])
		}
		if app := matchExeName(exe); app != "" {
			return app
		}
		if app := matchScriptExt(rawTok); app != "" {
			return app
		}
		return ""
	}
	return ""
}

func openApp(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-a" && i+1 < len(args) {
			name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(args[i+1]), ".app"))
			switch {
			case strings.Contains(name, "xcode"):
				return "swift"
			case strings.Contains(name, "docker"):
				return "docker"
			case strings.Contains(name, "chrome"), strings.Contains(name, "chromium"):
				return "chrome"
			case strings.Contains(name, "figma"):
				return "figma"
			case strings.Contains(name, "slack"):
				return "slack"
			case strings.Contains(name, "notion"):
				return "notion"
			case strings.Contains(name, "linear"):
				return "linear"
			case strings.Contains(name, "terminal"), strings.Contains(name, "iterm"), strings.Contains(name, "ghostty"), strings.Contains(name, "warp"):
				return "shell"
			}
			return "apple"
		}
	}
	return "apple"
}

func shellCommandArg(args []string) (string, bool) {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			return "", false
		}
		if tok == "-c" || tok == "--command" {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
		if strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "--") && strings.ContainsRune(tok[1:], 'c') {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
		if tok == "-o" || tok == "+o" {
			i++
			continue
		}
		if !strings.HasPrefix(tok, "-") && !strings.HasPrefix(tok, "+") {
			return "", false
		}
	}
	return "", false
}

func normalizeExe(tok string) string {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return ""
	}
	tok = strings.ReplaceAll(tok, "\\", "/")
	base := path.Base(tok)
	base = strings.ToLower(base)
	base = strings.TrimSuffix(base, ".exe")
	return base
}

func matchScriptExt(tok string) string {
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(tok, "\\", "/")))
	switch ext {
	case ".py", ".pyw":
		return "python"
	case ".ts", ".tsx", ".mts", ".cts":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "nodejs"
	case ".rb":
		return "ruby"
	case ".php":
		return "php"
	case ".swift":
		return "swift"
	case ".sh", ".bash", ".zsh":
		return "shell"
	}
	return ""
}

func matchExeName(exe string) string {
	switch exe {
	// Python ecosystem
	case "python", "python2", "python3", "pypy", "pypy3",
		"pip", "pip2", "pip3", "pipx",
		"pytest", "py.test", "uv", "uvx",
		"poetry", "pipenv", "conda", "mamba", "micromamba",
		"ruff", "mypy", "pyright", "flake8", "black", "isort", "pylint",
		"uvicorn", "gunicorn", "flask", "django-admin", "celery", "alembic",
		"ipython", "jupyter", "scrapy", "streamlit", "gradio", "pdm", "hatch", "rye", "tox", "nox":
		return "python"

	// Go ecosystem
	case "go", "gofmt", "goimports", "golangci-lint", "gopls", "dlv", "delve", "air", "mockgen", "staticcheck", "govulncheck", "goreleaser", "wire", "sqlc":
		return "go"

	// TypeScript
	case "tsc", "tsx", "ts-node", "tsup", "typedoc":
		return "typescript"

	// Node.js / JS ecosystem
	case "node", "nodejs", "npm", "pnpm", "yarn", "yarnpkg", "corepack", "nvm", "fnm",
		"vite", "vitest", "jest", "mocha", "ava", "webpack", "esbuild", "rollup", "parcel",
		"turbo", "nx", "eslint", "prettier", "biome", "oxlint",
		"next", "nuxt", "astro", "svelte-kit", "remix", "gatsby",
		"playwright", "cypress", "storybook", "pm2", "nodemon", "ts-jest":
		return "nodejs"

	// Bun & Deno
	case "bun", "bunx":
		return "bun"
	case "deno":
		return "deno"

	// Rust ecosystem
	case "cargo", "rustc", "rustup", "rustfmt", "rust-analyzer", "clippy-driver", "cargo-nextest", "cargo-clippy", "cargo-watch", "maturin", "wasm-pack", "trunk":
		return "rust"

	// Git, GitHub & GitLab
	case "git", "git-lfs", "lazygit", "tig":
		return "git"
	case "gh":
		return "github"
	case "glab":
		return "gitlab"

	// Cloud, hosting & developer platforms
	case "aws", "sam", "cdk", "eksctl":
		return "aws"
	case "gcloud", "gsutil", "bq":
		return "gcloud"
	case "wrangler", "cloudflared":
		return "cloudflare"
	case "vercel", "vc":
		return "vercel"
	case "supabase":
		return "supabase"
	case "sentry-cli":
		return "sentry"
	case "google-chrome", "chromium", "chrome", "chromedriver":
		return "chrome"

	// Containers & Kubernetes
	case "docker", "docker-compose", "docker-buildx", "podman", "podman-compose", "nerdctl", "colima", "orb", "orbctl", "lima", "limactl", "buildah", "skopeo":
		return "docker"
	case "kubectl", "helm", "k9s", "minikube", "kind", "kustomize", "kubectx", "kubens", "argocd", "flux", "k3s", "k3d", "stern", "skaffold", "tilt":
		return "kubernetes"

	// Swift / Xcode
	case "swift", "swiftc", "swiftlint", "swiftformat", "xcodebuild", "xcodegen", "xcode-select", "simctl", "pod", "fastlane", "tuist", "carthage", "mint":
		return "swift"

	// Java / JVM
	case "java", "javac", "javap", "jar", "jshell", "jps", "jstack", "gradle", "gradlew", "mvn", "mvnw", "kotlin", "kotlinc", "scala", "scalac", "sbt", "clojure", "lein":
		return "java"

	// Ruby
	case "ruby", "bundle", "bundler", "gem", "rake", "rails", "rspec", "irb", "rubocop", "pry", "puma", "sidekiq":
		return "ruby"

	// PHP
	case "php", "php-fpm", "composer", "artisan", "phpunit", "phpstan", "psalm", "pint", "wp":
		return "php"

	// C / C++ / Native build systems
	case "gcc", "g++", "cc", "c++", "clang", "clang++", "cmake", "ctest", "cpack", "ninja", "make", "gmake", "bazel", "bazelisk", "meson", "lldb", "gdb", "valgrind", "autoconf", "automake":
		return "cpp"

	// Databases
	case "psql", "pg_dump", "pg_restore", "createdb", "dropdb", "postgres", "sqlite3", "sqlite", "mysql", "mysqldump", "mariadb", "mongosh", "mongo", "redis-cli", "duckdb", "clickhouse-client", "clickhouse", "prisma", "drizzle-kit":
		return "database"

	// Apple / macOS tools
	case "osascript", "pbcopy", "pbpaste", "defaults", "launchctl", "plutil", "sips", "mdfind", "mdls", "codesign", "security", "say", "screencapture", "diskutil", "pkgutil", "installer", "hdiutil", "sw_vers", "system_profiler", "networksetup", "scutil", "tmutil", "afplay":
		return "apple"

	// Homebrew
	case "brew":
		return "brew"

	// Infrastructure as Code
	case "terraform", "tofu", "opentofu", "pulumi", "ansible", "ansible-playbook", "packer", "vagrant":
		return "terraform"

	// Media
	case "ffmpeg", "ffprobe", "ffplay":
		return "ffmpeg"

	// Built-in coding agents
	case "claude":
		return catalog.Claude
	case "codex":
		return catalog.Codex
	case "agy", "antigravity":
		return catalog.Antigravity
	case "pi":
		return catalog.Pi
	}

	// Version-suffixed executables like python3.12, go1.24, gcc-14, clang-18, php8.3, ruby3.3.
	for _, vp := range []struct {
		prefix, app string
	}{
		{"python", "python"},
		{"pip", "python"},
		{"pypy", "python"},
		{"go1.", "go"},
		{"node", "nodejs"},
		{"ruby", "ruby"},
		{"php", "php"},
		{"gcc-", "cpp"},
		{"g++-", "cpp"},
		{"clang-", "cpp"},
		{"clang++-", "cpp"},
		{"psql-", "database"},
		{"java", "java"},
	} {
		if strings.HasPrefix(exe, vp.prefix) && isVersionSuffix(strings.TrimPrefix(exe, vp.prefix)) {
			return vp.app
		}
	}
	return ""
}

func isVersionSuffix(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '-' {
		s = s[1:]
		if s == "" {
			return false
		}
	}
	hasDigit := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
			continue
		}
		if c == '.' {
			continue
		}
		return false
	}
	return hasDigit
}

func isEnvAssignment(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func isSetupSegment(tokens []string) bool {
	i := 0
	for i < len(tokens) && isEnvAssignment(tokens[i]) {
		i++
	}
	if i >= len(tokens) {
		return true
	}
	switch normalizeExe(tokens[i]) {
	case "cd", "pushd", "popd", "export", "unset", "set", "shopt", "true", "pwd", "mkdir", "source", ".", "umask", "ulimit":
		return true
	}
	return false
}

func isPipeFeeder(tokens []string) bool {
	i := 0
	for i < len(tokens) && isEnvAssignment(tokens[i]) {
		i++
	}
	if i >= len(tokens) {
		return false
	}
	switch normalizeExe(tokens[i]) {
	case "cat", "echo", "printf", "yes", "head", "tail", "curl", "wget", "find", "fd", "ls":
		return true
	}
	return false
}

// splitShellSegments splits a shell command on top-level `&&`, `||`, `;`, or
// newlines, while stopping before heredoc bodies so embedded script lines are
// never mistaken for shell commands.
func splitShellSegments(cmd string) []string {
	var segments []string
	var buf strings.Builder
	var quote byte
	escaped := false
	hasHeredoc := false
	flush := func() {
		if seg := strings.TrimSpace(buf.String()); seg != "" {
			segments = append(segments, seg)
		}
		buf.Reset()
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if escaped {
			buf.WriteByte(c)
			escaped = false
			continue
		}
		if quote == '\'' {
			buf.WriteByte(c)
			if c == '\'' {
				quote = 0
			}
			continue
		}
		if quote == '"' {
			buf.WriteByte(c)
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				quote = 0
			}
			continue
		}
		switch c {
		case '\\':
			buf.WriteByte(c)
			escaped = true
		case '\'', '"':
			buf.WriteByte(c)
			quote = c
		case '<':
			buf.WriteByte(c)
			if i+1 < len(cmd) && cmd[i+1] == '<' {
				buf.WriteByte('<')
				i++
				hasHeredoc = true
			}
		case ';':
			flush()
		case '\n':
			flush()
			if hasHeredoc {
				return segments
			}
		case '&':
			if i+1 < len(cmd) && cmd[i+1] == '&' {
				flush()
				i++
			} else {
				buf.WriteByte(c)
			}
		case '|':
			if i+1 < len(cmd) && cmd[i+1] == '|' {
				flush()
				i++
			} else {
				buf.WriteByte(c)
			}
		default:
			buf.WriteByte(c)
		}
	}
	flush()
	return segments
}

func splitShellPipes(segment string) []string {
	var stages []string
	var buf strings.Builder
	var quote byte
	escaped := false
	for i := 0; i < len(segment); i++ {
		c := segment[i]
		if escaped {
			buf.WriteByte(c)
			escaped = false
			continue
		}
		if quote == '\'' {
			buf.WriteByte(c)
			if c == '\'' {
				quote = 0
			}
			continue
		}
		if quote == '"' {
			buf.WriteByte(c)
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				quote = 0
			}
			continue
		}
		switch c {
		case '\\':
			buf.WriteByte(c)
			escaped = true
		case '\'', '"':
			buf.WriteByte(c)
			quote = c
		case '|':
			if s := strings.TrimSpace(buf.String()); s != "" {
				stages = append(stages, s)
			}
			buf.Reset()
		default:
			buf.WriteByte(c)
		}
	}
	if s := strings.TrimSpace(buf.String()); s != "" {
		stages = append(stages, s)
	}
	return stages
}

func tokenizeShell(stage string) []string {
	var tokens []string
	var buf strings.Builder
	var quote byte
	escaped := false
	inToken := false
	flush := func() {
		if inToken {
			tokens = append(tokens, buf.String())
			buf.Reset()
			inToken = false
		}
	}
	for i := 0; i < len(stage); i++ {
		c := stage[i]
		if escaped {
			buf.WriteByte(c)
			inToken = true
			escaped = false
			continue
		}
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			} else {
				buf.WriteByte(c)
			}
			inToken = true
			continue
		}
		if quote == '"' {
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				quote = 0
			} else {
				buf.WriteByte(c)
			}
			inToken = true
			continue
		}
		switch c {
		case '\\':
			escaped = true
			inToken = true
		case '\'', '"':
			quote = c
			inToken = true
		case ' ', '\t', '\r':
			flush()
		case '<', '>':
			// Stop before redirections / heredocs (e.g. `python3 - <<'EOF'`).
			flush()
			return tokens
		default:
			buf.WriteByte(c)
			inToken = true
		}
	}
	flush()
	return tokens
}
