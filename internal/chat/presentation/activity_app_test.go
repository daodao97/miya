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
