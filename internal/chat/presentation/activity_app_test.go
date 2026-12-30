package presentation

import (
	"testing"

	"miya/internal/chat/model"
)

func TestCommandApp(t *testing.T) {
	cases := []struct {
		cmd  string
		want string
	}{
		{"python3 - <<'EOF'\nprint('hi')\nEOF", "python"},
		{"python3 - <<'EOF...", "python"},
		{"/usr/bin/python3.12 script.py", "python"},
		{"./.venv/bin/pytest -q tests/", "python"},
		{"uv run pytest tests/unit", "python"},
		{"cd /Users/daodao/work && FOO=1 BAR='a b' python3 main.py", "python"},
		{"/bin/zsh -lc 'cd /tmp && python3 -m http.server'", "python"},
		{"bash -c \"env GOOS=darwin go test ./...\"", "go"},
		{"sudo docker compose up -d", "docker"},
		{"timeout 30 npm run build", "nodejs"},
		{"npx tsc --noEmit", "typescript"},
		{"npx playwright test", "nodejs"},
		{"bun run dev", "bun"},
		{"deno test", "deno"},
		{"cargo test --workspace", "rust"},
		{"git status -sb", "git"},
		{"gh pr view 42", "github"},
		{"kubectl get pods -A", "kubernetes"},
		{"xcrun swift test", "swift"},
		{"xcodebuild -scheme Miya build", "swift"},
		{"./gradlew test", "java"},
		{"bundle exec rspec", "ruby"},
		{"php artisan test", "php"},
		{"clang++ -O2 main.cpp", "cpp"},
		{"cat schema.sql | psql -d app", "database"},
		{"osascript -e 'tell app \"Music\" to play'", "apple"},
		{"open -a Xcode MyApp.xcodeproj", "swift"},
		{"brew install ripgrep", "brew"},
		{"terraform plan", "terraform"},
		{"ffmpeg -i input.mp4 output.webm", "ffmpeg"},
		{"./scripts/install-macos.py", "python"},
		{"./scripts/release.sh", "shell"},
		{"bash deploy.sh", "shell"},
		{"zsh -lc 'for f in *.txt; do echo $f; done'", "shell"},
		{"claude --version", "claude-code"},
		{"codex --help", "codex"},
		{"agy status", "antigravity"},
		{"ls -la && git status -s", "git"},
		{"zsh -ic 'ls -la && git status -s'", "git"},
		{"echo checking && python3 main.py", "python"},
		{"find . -name '*.go' | xargs gofmt -w", "go"},
		{"glab mr list", "gitlab"},
		{"aws s3 ls", "aws"},
		{"gcloud auth list", "gcloud"},
		{"wrangler deploy", "cloudflare"},
		{"vercel --prod", "vercel"},
		{"supabase status", "supabase"},
		{"sentry-cli releases list", "sentry"},
		{"open -a 'Google Chrome' https://example.com", "chrome"},
		{"open -a Figma design.fig", "figma"},
		{"ls -la", ""},
		{"rg -n foo .", ""},
		{"pwd", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := CommandApp(tc.cmd); got != tc.want {
			t.Errorf("CommandApp(%q) = %q, want %q", tc.cmd, got, tc.want)
		}
	}
}

func TestActivityApp(t *testing.T) {
	cases := []struct {
		name string
		msg  model.Message
		want string
	}{
		{
			name: "codex commandExecution python",
			msg: model.Message{
				Kind:   "commandExecution",
				Status: "inProgress",
				Item:   &model.Activity{Command: "python3 - <<'EOF'\nimport sys\nEOF"},
			},
			want: "python",
		},
		{
			name: "codex read-only command action is not treated as app",
			msg: model.Message{
				Kind:   "commandExecution",
				Status: "completed",
				Item: &model.Activity{
					Command: "python3 -c 'print(open(\"a.go\").read())'",
					CommandActions: []struct {
						Type  string `json:"type"`
						Name  string `json:"name"`
						Path  string `json:"path"`
						Query string `json:"query"`
					}{{Type: "read", Path: "a.go"}},
				},
			},
			want: "",
		},
		{
			name: "claude Bash tool",
			msg: model.Message{
				Kind:    "claudeTool",
				Status:  "inProgress",
				Content: "Bash\n{\"command\":\"go test ./internal/chat/...\"}\n",
			},
			want: "go",
		},
		{
			name: "claude Read tool ignored",
			msg: model.Message{
				Kind:    "claudeTool",
				Status:  "inProgress",
				Content: "Read\n{\"file_path\":\"/tmp/python3.py\"}\n",
			},
			want: "",
		},
		{
			name: "antigravity execute presentation with raw command title",
			msg: model.Message{
				Kind:   "tool",
				Status: "inProgress",
				Presentation: &model.MessagePresentation{
					Title:  "python3 - <<'EOF...",
					Icon:   "terminal-2",
					Action: "execute",
				},
			},
			want: "python",
		},
		{
			name: "antigravity execute presentation with localized prefix",
			msg: model.Message{
				Kind:   "tool",
				Status: "inProgress",
				Presentation: &model.MessagePresentation{
					Title:  "正在运行 go test ./internal/controller/...",
					Icon:   "terminal-2",
					Action: "execute",
				},
			},
			want: "go",
		},
		{
			name: "antigravity execute with JSON CommandLine fallback",
			msg: model.Message{
				Kind:   "tool",
				Status: "inProgress",
				Presentation: &model.MessagePresentation{
					Title:   "Run test suite",
					Icon:    "terminal-2",
					Action:  "execute",
					Content: `{"CommandLine":"pytest -q"}`,
				},
			},
			want: "python",
		},
		{
			name: "edit action ignored even if filename matches",
			msg: model.Message{
				Kind:   "tool",
				Status: "completed",
				Presentation: &model.MessagePresentation{
					Title:  "Edit python.py",
					Icon:   "file",
					Action: "edit",
				},
			},
			want: "",
		},
		{
			name: "mcpToolCall ignored",
			msg: model.Message{
				Kind:   "mcpToolCall",
				Status: "inProgress",
				Presentation: &model.MessagePresentation{
					Title: "python tool",
					Icon:  "terminal-2",
				},
			},
			want: "",
		},
		{
			name: "external github mcpToolCall gets brand app",
			msg: model.Message{
				Kind:   "mcpToolCall",
				Status: "completed",
				Item:   &model.Activity{Server: "github", Tool: "list_pull_requests"},
			},
			want: "github",
		},
		{
			name: "external postgres mcpToolCall gets database brand app",
			msg: model.Message{
				Kind:   "mcpToolCall",
				Status: "completed",
				Item:   &model.Activity{Server: "postgres-prod", Tool: "query"},
			},
			want: "database",
		},
		{
			name: "claude external figma MCP tool gets brand app",
			msg: model.Message{
				Kind:    "claudeTool",
				Status:  "completed",
				Content: "mcp__figma__get_file\n{\"file_key\":\"abc\"}\n",
			},
			want: "figma",
		},
		{
			name: "miya mcpToolCall uses semantic icon not brand app",
			msg: model.Message{
				Kind:   "mcpToolCall",
				Status: "completed",
				Item:   &model.Activity{Server: "miya", Tool: "list_threads"},
			},
			want: "",
		},
		{
			name: "antigravity ls && git status gets git app",
			msg: model.Message{
				Kind:   "tool",
				Status: "completed",
				Presentation: &model.MessagePresentation{
					Title:  "ls -la && git status -s",
					Icon:   "terminal-2",
					Action: "execute",
				},
			},
			want: "git",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := Message(tc.msg)
			if got := ActivityApp(tc.msg, p); got != tc.want {
				t.Fatalf("ActivityApp() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCommandIcon(t *testing.T) {
	cases := []struct {
		cmd  string
		want string
	}{
		{"find . -maxdepth 4 -not -path '*/*/*'", "search"},
		{"rg -n foo internal/", "search"},
		{"grep -rn TODO .", "search"},
		{"ls -la", "folder"},
		{"rtk ls -la\necho hi", "folder"},
		{"tree -L 2", "folder"},
		{"mkdir -p build/out", "folder-plus"},
		{"cat README.md", "file-text"},
		{"head -n 20 main.go", "file-text"},
		{"diff -u a.txt b.txt", "file-diff"},
		{"curl -sS https://example.com", "globe"},
		{"ssh prod 'uptime'", "server"},
		{"rsync -av src/ host:dst/", "server"},
		{"tar -czf out.tar.gz dist/", "archive"},
		{"rm -rf tmp/", "trash-2"},
		{"sleep 3", "clock"},
		{"jq '.items[]' data.json", "code"},
		{"unknown-binary --flag", ""},
	}
	for _, tc := range cases {
		if got := CommandIcon(tc.cmd); got != tc.want {
			t.Errorf("CommandIcon(%q) = %q, want %q", tc.cmd, got, tc.want)
		}
	}
}

func TestReadActivityIconFromStoredTitle(t *testing.T) {
	for _, tc := range []struct {
		title string
		want  string
	}{
		{"Read main.go", "file-code"},
		{"读取 目录/图片.png", "photo"},
		{"已读取 数据.csv", "chart-bar"},
		{"正在读取 backup.zip", "archive"},
		{"Read", "file-text"},
	} {
		p := Message(model.Message{Kind: "tool", Presentation: &model.MessagePresentation{
			Title: tc.title, Action: "read", Icon: "file-text",
		}})
		if p.Icon != tc.want || p.Title != tc.title {
			t.Errorf("read %q: got icon %q, title %q, want icon %q and original title", tc.title, p.Icon, p.Title, tc.want)
		}
	}
}

func TestConcreteActivityIcons(t *testing.T) {
	cases := []struct {
		name     string
		msg      model.Message
		wantIcon string
		wantApp  string
	}{
		{
			name: "antigravity find command",
			msg: model.Message{
				Kind: "tool", Status: "completed",
				Presentation: &model.MessagePresentation{Title: "find . -maxdepth 4 -not -path '*/*/*'", Icon: "terminal-2", Action: "execute"},
			},
			wantIcon: "search",
		},
		{
			name: "antigravity ls && git status",
			msg: model.Message{
				Kind: "tool", Status: "completed",
				Presentation: &model.MessagePresentation{Title: "ls -la && git status -s", Icon: "terminal-2", Action: "execute"},
			},
			wantIcon: "terminal-2",
			wantApp:  "git",
		},
		{
			name: "antigravity read toml config",
			msg: model.Message{
				Kind: "tool", Status: "completed",
				Presentation: &model.MessagePresentation{Title: "File .codex/config.toml", Icon: "file-text", Action: "read"},
			},
			wantIcon: "file-code",
		},
		{
			name: "antigravity read image",
			msg: model.Message{
				Kind: "tool", Status: "completed",
				Presentation: &model.MessagePresentation{Title: "File assets/logo.png", Icon: "file-text", Action: "read"},
			},
			wantIcon: "photo",
		},
		{
			name: "antigravity read plain step log",
			msg: model.Message{
				Kind: "tool", Status: "completed",
				Presentation: &model.MessagePresentation{Title: "File ../../../.gemini/antigravity-cli/brain/id/.system_generated/step", Icon: "file-text", Action: "read"},
			},
			wantIcon: "file-text",
		},
		{
			name: "antigravity edit python file upgrades blank file icon",
			msg: model.Message{
				Kind: "tool", Status: "completed",
				Presentation: &model.MessagePresentation{Title: "File ../../../scratch/focusbi.py", Icon: "file", Action: "edit"},
			},
			wantIcon: "edit",
		},
		{
			name: "antigravity resource miya guide",
			msg: model.Message{
				Kind: "tool", Status: "completed",
				Presentation: &model.MessagePresentation{Title: "Resource miya://openui/guide", Icon: "file-text", Action: "read"},
			},
			wantIcon: "book",
		},
		{
			name: "antigravity resource workspace guide",
			msg: model.Message{
				Kind: "tool", Status: "completed",
				Presentation: &model.MessagePresentation{Title: "Resource miya://guide/workspace", Icon: "file-text", Action: "read"},
			},
			wantIcon: "book",
		},
		{
			name: "antigravity MCP Tool list_threads",
			msg: model.Message{
				Kind: "mcpToolCall", Status: "completed",
				Item:         &model.Activity{Server: "miya", Tool: "list_threads"},
				Presentation: &model.MessagePresentation{Title: "MCP Tool list_threads", Icon: "terminal-2"},
			},
			wantIcon: "messages",
		},
		{
			name: "antigravity MCP Tool read_thread",
			msg: model.Message{
				Kind: "mcpToolCall", Status: "completed",
				Item:         &model.Activity{Server: "miya", Tool: "read_thread"},
				Presentation: &model.MessagePresentation{Title: "MCP Tool read_thread", Icon: "terminal-2"},
			},
			wantIcon: "message-circle",
		},
		{
			name: "antigravity MCP Tool miya_read with action",
			msg: model.Message{
				Kind: "mcpToolCall", Status: "completed",
				Item:         &model.Activity{Server: "miya", Tool: "miya_read", Arguments: []byte(`{"action":"search_memory","args":{"query":"bot"}}`)},
				Presentation: &model.MessagePresentation{Title: "MCP Tool miya_read", Icon: "terminal-2"},
			},
			wantIcon: "brain",
		},
		{
			name: "antigravity MCP Tool miya_read list_bots",
			msg: model.Message{
				Kind: "mcpToolCall", Status: "completed",
				Item:         &model.Activity{Server: "miya", Tool: "miya_read", Arguments: []byte(`{"action":"list_bots"}`)},
				Presentation: &model.MessagePresentation{Title: "MCP Tool miya_read", Icon: "terminal-2"},
			},
			wantIcon: "robot",
		},
		{
			name: "antigravity MCP Tool miya_read fallback without action",
			msg: model.Message{
				Kind: "mcpToolCall", Status: "completed",
				Item:         &model.Activity{Server: "miya", Tool: "miya_read"},
				Presentation: &model.MessagePresentation{Title: "MCP Tool miya_read", Icon: "terminal-2"},
			},
			wantIcon: "eye",
		},
		{
			name: "unknown external MCP tool uses plug instead of terminal",
			msg: model.Message{
				Kind: "mcpToolCall", Status: "completed",
				Item:         &model.Activity{Server: "custom", Tool: "do_magic"},
				Presentation: &model.MessagePresentation{Title: "MCP Tool do_magic", Icon: "terminal-2"},
			},
			wantIcon: "plug",
		},
		{
			name: "codex read-only commandAction read code file",
			msg: model.Message{
				Kind: "commandExecution", Status: "completed",
				Item: &model.Activity{
					Command: "sed -n '1,20p' main.go",
					CommandActions: []struct {
						Type  string `json:"type"`
						Name  string `json:"name"`
						Path  string `json:"path"`
						Query string `json:"query"`
					}{{Type: "read", Path: "main.go"}},
				},
			},
			wantIcon: "file-code",
		},
		{
			name: "codex read-only commandAction search",
			msg: model.Message{
				Kind: "commandExecution", Status: "completed",
				Item: &model.Activity{
					Command: "rg foo",
					CommandActions: []struct {
						Type  string `json:"type"`
						Name  string `json:"name"`
						Path  string `json:"path"`
						Query string `json:"query"`
					}{{Type: "search", Query: "foo"}},
				},
			},
			wantIcon: "search",
		},
		{
			name:     "codex webSearch",
			msg:      model.Message{Kind: "webSearch", Status: "completed", Item: &model.Activity{Query: "golang"}},
			wantIcon: "globe",
		},
		{
			name:     "codex fileChange",
			msg:      model.Message{Kind: "fileChange", Status: "completed"},
			wantIcon: "edit",
		},
		{
			name:     "codex diff",
			msg:      model.Message{Kind: "diff", Status: "completed"},
			wantIcon: "file-diff",
		},
		{
			name:     "codex imageView",
			msg:      model.Message{Kind: "imageView", Status: "completed"},
			wantIcon: "photo",
		},
		{
			name:     "codex reasoning",
			msg:      model.Message{Kind: "reasoning", Status: "completed", Content: "Thinking hard"},
			wantIcon: "bulb",
		},
		{
			name:     "codex hookPrompt",
			msg:      model.Message{Kind: "hookPrompt", Status: "completed"},
			wantIcon: "webhook",
		},
		{
			name:     "claude Grep uses search",
			msg:      model.Message{Kind: "claudeTool", Status: "completed", Content: "Grep\n{\"pattern\":\"foo\"}\n"},
			wantIcon: "search",
		},
		{
			name:     "claude Skill uses book",
			msg:      model.Message{Kind: "claudeTool", Status: "completed", Content: "Skill\n{\"skill\":\"miya-ui\"}\n"},
			wantIcon: "book",
		},
		{
			name:     "claude MCP tool uses semantic icon",
			msg:      model.Message{Kind: "claudeTool", Status: "completed", Content: "mcp__miya__request_desktop_control\n{\"reason\":\"login\"}\n"},
			wantIcon: "device-desktop",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := Message(tc.msg)
			if p.Icon != tc.wantIcon {
				t.Errorf("Message().Icon = %q, want %q", p.Icon, tc.wantIcon)
			}
			if gotApp := ActivityApp(tc.msg, p); gotApp != tc.wantApp {
				t.Errorf("ActivityApp() = %q, want %q", gotApp, tc.wantApp)
			}
		})
	}
}
