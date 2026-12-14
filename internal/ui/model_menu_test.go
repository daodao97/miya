package desktopui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/controller"
	svcproto "miya/internal/service/protocol"
	"miya/internal/widgets"
)

func TestComposerModelMenu(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			app, view := motionApp(t)
			defer view.Close()
			t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
			app.Appearance = appearance
			empty := "No matching models"
			if appearance == "dark" {
				view.SetLocale("zh-Hans")
				empty = "没有匹配的模型"
			}
			cc := app.C.(*controller.Controller)
			models := make([]svcproto.LegacyModel, 38)
			for i := range models {
				models[i].Model = fmt.Sprintf("gemini-flash-%02d", i)
			}
			models[36].Model = "claude-opus-5-5"
			models[37].Model = "claude-opus-5-5-high"
			cc.ApplyState(svcproto.State{
				Cwd: "/repo", Ready: true,
				AgentAccounts: map[string]bool{model.AgentCodex: true},
				Models:        models, Model: models[0].Model,
			})
			view.Resize(800, 580)
			app.Refresh()
			view.Advance(time.Second)
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
				view.Advance(time.Second)
			}
			click(models[0].Model)
			snapshot := func(suffix string) {
				t.Helper()
				dir := os.Getenv("MIYA_SNAPSHOT")
				if dir == "" {
					return
				}
				f, err := os.Create(filepath.Join(dir, "model-menu-"+appearance+suffix+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, view.Image()); err != nil {
					t.Fatal(err)
				}
			}
			snapshot("")
			row, ok := view.Find(models[2].Model)
			if !ok || row.Y < 0 || view.HasText(models[37].Model) {
				t.Fatalf("expected bounded results, row=%v texts=%q", row, view.Texts())
			}
			view.Scroll(ui.Point{X: row.X + 8, Y: row.Y + 8}, 0, 1500)
			view.Advance(time.Second)
			app.Refresh()
			view.Advance(time.Second)
			if last, ok := view.Find(models[37].Model); !ok || last.Y+last.H > 580 {
				t.Fatalf("last model unreachable: %v %q", last, view.Texts())
			}
			view.Type("no-such-model")
			view.Advance(time.Second)
			snapshot("-empty")
			view.Key(0, ui.KeyEnter)
			if !view.HasText(empty) || view.HasText(models[37].Model) {
				t.Fatalf("empty results: %q", view.Texts())
			}
			view.Key(ui.Cmd, ui.KeyA)
			view.Type("OPUS")
			view.Advance(time.Second)
			snapshot("-filtered")
			if !view.HasExactText(models[36].Model) || !view.HasExactText(models[37].Model) || view.HasText(models[2].Model) {
				t.Fatalf("filtered results: %q", view.Texts())
			}
			view.Key(0, ui.KeyDown)
			view.Key(0, ui.KeyEnter)
			view.Advance(time.Second)
			if app.modelOpen || cc.Model() != models[37].Model {
				t.Fatalf("keyboard selection: open=%t model=%q", app.modelOpen, cc.Model())
			}
			click(models[37].Model)
			if !view.HasText(models[35].Model) {
				t.Fatalf("reopening should reveal current selection without a filter: %q", view.Texts())
			}
			click(models[35].Model)
			if app.modelOpen || cc.Model() != models[35].Model {
				t.Fatalf("mouse selection: open=%t model=%q", app.modelOpen, cc.Model())
			}
			click(models[35].Model)
			view.Type("flash")
			view.Key(0, ui.KeyEscape)
			view.Advance(time.Second)
			if app.modelOpen || cc.Model() != models[35].Model || cc.State().Draft() != "" {
				t.Fatal("Escape should dismiss search without changing the model or draft")
			}
		})
	}
}
