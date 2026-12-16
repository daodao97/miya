package integration

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
	"miya/internal/controller"
)

func TestForkMessageToComposer(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			app, tt := testApp(t)
			defer tt.Close()
			app.Appearance = theme
			tt.SetDark(theme == "dark")
			c := app.C.(*controller.Controller)
			c.Serial = 20
			c.Pi.Binary = "/unused/pi"
			notes := filepath.Join(c.Cwd, "notes.txt")
			unsent := filepath.Join(c.Cwd, "draft.txt")
			for _, path := range []string{notes, unsent} {
				if err := os.WriteFile(path, []byte("context"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			const prompt = "Install both"
			src := model.Thread{ID: 1, Agent: catalog.Pi, ServerID: "source", Title: "Build options", HistoryLoaded: true, Resumed: true, Draft: "Unsent follow-up", Messages: []model.Message{
				{ID: 10, Role: "user", Content: "Prepare the build"},
				{ID: 11, Role: "assistant", Content: "Ready", Status: "completed"},
				{ID: 12, Role: "user", Content: prompt + "\n📎 notes.txt", Attachments: []string{notes}},
				{ID: 13, Role: "assistant", Content: "Installed both", Status: "completed"},
				{ID: 14, Role: "user", Content: "Run tests"},
			}}
			c.SetThreads([]model.Thread{src})
			c.SelectThread(src)
			c.AddAttachments([]string{unsent})
			tt.Frame()
			tt.Advance(time.Second)
			r, ok := tt.Find(prompt + " 📎 notes.txt")
			if !ok {
				t.Fatalf("missing user message: %q", tt.Texts())
			}
			tt.MoveTo(ui.Point{X: r.X + 4, Y: r.Y + 4})
			tt.Frame()
			if err := tt.Click("Fork conversation"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			branch := c.Current()
			if branch.ID == 0 || branch.ID == src.ID || branch.Busy || len(branch.Queue) != 0 || len(c.Threads()) != 2 {
				t.Fatalf("expected one new idle conversation, active = %d, busy = %v, queued = %d", branch.ID, branch.Busy, len(branch.Queue))
			}
			if len(branch.Messages) != 2 || branch.Messages[0].Content != src.Messages[0].Content || branch.Messages[1].Content != src.Messages[1].Content {
				t.Fatalf("expected the two messages preceding the selected prompt, got %d messages", len(branch.Messages))
			}
			checkDraft := func(id int, text, path string) {
				t.Helper()
				tt.Frame()
				doc := app.Complete.Input.Doc
				if c.Active() != id || c.Draft() != text || doc == nil || conversation.InlineThreadRaw(doc.Text()) != text {
					t.Fatalf("expected thread %d with composer text %q, got thread %d draft %q", id, text, c.Active(), c.Draft())
				}
				if !slices.Equal(c.Attachments(), []string{path}) {
					t.Fatalf("thread %d attachments = %v, want only %s", id, c.Attachments(), path)
				}
			}
			checkDraft(branch.ID, prompt, notes)
			saveMobileNativeSnapshot(t, tt, "fork-draft-"+theme)
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("Install desktop")
			checkDraft(branch.ID, "Install desktop", notes)
			tt.Key(ui.Ctrl, ui.KeyTab)
			checkDraft(src.ID, src.Draft, unsent)
			if !reflect.DeepEqual(c.Current().Messages, src.Messages) || c.Current().ServerID != src.ServerID {
				t.Fatal("forking changed the original conversation")
			}
			tt.Key(ui.Ctrl, ui.KeyTab)
			checkDraft(branch.ID, "Install desktop", notes)
		})
	}
}
