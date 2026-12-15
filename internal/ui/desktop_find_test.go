package desktopui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/widgets"
	"miya/locales"
)

func TestFindInConversationNavigatesHistory(t *testing.T) {
	app, view := motionApp(t)
	defer view.Close()
	cc := app.C.(*controller.Controller)
	messages := []model.Message{{ID: 1, Role: "user", Content: "First Needle"}}
	for i := 2; i < 40; i++ {
		messages = append(messages, model.Message{ID: i, Role: "user", Content: fmt.Sprintf("history %02d", i)})
	}
	messages = append(messages, model.Message{ID: 40, Role: "assistant", Content: "目标 **NEEDLE** and `needle`", Status: "completed"})
	cc.SetThreads([]model.Thread{{ID: 1, Title: "Needle", HistoryLoaded: true, Messages: messages}})
	cc.SetActive(1)
	view.Advance(time.Second)
	list := app.ListFor(1)
	if first, _ := list.Visible(); first == 0 {
		t.Fatal("expected first match to start outside the viewport")
	}
	const draft = "unsent needle"
	view.Type(draft)
	if cc.Draft() != draft {
		t.Fatalf("failed to type in composer before search: %q", cc.Draft())
	}
	view.Key(ui.Cmd, ui.KeyF)
	field := tr("Find in conversation")
	if !view.Focused(field) {
		t.Fatal("Cmd+F did not focus conversation search from the composer")
	}
	check := func(count string, row int) {
		t.Helper()
		view.Advance(time.Second)
		if !view.HasExactText(count) {
			t.Fatalf("expected counter %q, got %q", count, view.Texts())
		}
		if first, last := list.Visible(); row < first || row >= last {
			t.Fatalf("match %s is in row %d, visible rows [%d, %d)", count, row, first, last)
		}
	}
	view.Type("needle")
	check("1 / 3", 0)
	view.Key(0, ui.KeyEnter)
	check("2 / 3", len(messages)-1)
	view.Key(ui.Cmd, ui.KeyG)
	check("3 / 3", len(messages)-1)
	view.Key(0, ui.KeyEnter)
	check("1 / 3", 0)
	view.Key(ui.Shift, ui.KeyEnter)
	check("3 / 3", len(messages)-1)
	view.Key(ui.Cmd|ui.Shift, ui.KeyG)
	check("2 / 3", len(messages)-1)

	view.Key(ui.Cmd, ui.KeyF)
	view.Type("目标")
	check("1 / 1", len(messages)-1)
	list.ScrollTo(0, style.Start)
	view.Advance(time.Second)
	view.Key(0, ui.KeyEnter)
	check("1 / 1", len(messages)-1)
	view.Type("不存在")
	view.Key(0, ui.KeyEnter)
	if !view.HasExactText("0 / 0") || !view.Focused(field) {
		t.Fatal("Enter on an empty result should keep the search focused")
	}
	view.Key(0, ui.KeyEscape)
	if _, shown := view.Find(field); shown || !view.Focused(tr("Message ")+cc.CurrentAgentControls().Name()) || cc.Draft() != draft {
		t.Fatalf("Escape did not restore the composer and draft: search visible=%v, draft=%q", shown, cc.Draft())
	}
}

func TestFindInConversationButtonsAndThreadChange(t *testing.T) {
	app, view := motionApp(t)
	defer view.Close()
	cc := app.C.(*controller.Controller)
	cc.SetThreads([]model.Thread{
		{ID: 1, HistoryLoaded: true, Messages: []model.Message{{ID: 1, Role: "user", Content: "one one"}}},
		{ID: 2, HistoryLoaded: true, Messages: []model.Message{{ID: 2, Role: "user", Content: "one"}}},
	})
	cc.SetActive(1)
	view.Frame()
	view.Key(ui.Cmd, ui.KeyF)
	view.Type("one")
	for _, step := range []struct{ button, count string }{
		{tr("Next match"), "2 / 2"},
		{tr("Previous match"), "1 / 2"},
	} {
		if err := view.Click(step.button); err != nil {
			t.Fatal(err)
		}
		if !view.HasExactText(step.count) {
			t.Fatalf("after clicking %q expected %q", step.button, step.count)
		}
	}
	cc.SetActive(2)
	view.Frame()
	if _, shown := view.Find(tr("Find in conversation")); shown {
		t.Fatal("switching conversations left the old search open")
	}
	view.Key(ui.Cmd, ui.KeyF)
	if err := view.Click(tr("Close search")); err != nil {
		t.Fatal(err)
	}
	if _, shown := view.Find(tr("Find in conversation")); shown {
		t.Fatal("close button left search open")
	}
}

func TestFindInConversationSnapshot(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false); locales.SetCurrent("en") })
	app, view := motionApp(t)
	defer view.Close()
	view.SetLocale("zh-Hans")
	cc := app.C.(*controller.Controller)
	cc.SetThreads([]model.Thread{{ID: 1, Title: "消息索引", HistoryLoaded: true, Messages: []model.Message{
		{ID: 1, Role: "user", Content: "怎样更新会话的搜索索引？"},
		{ID: 2, Role: "assistant", Status: "completed", Content: "## 更新策略\n\n先读取**会话记录**，再更新搜索索引。\n\n- 首次加载时构建索引\n- 新消息到达时只更新新增部分\n\n```go\nfunc update() {\n    // 更新索引\n    index.Refresh()\n}\n```\n\n用 `index.Refresh()` 可以立即刷新索引。"},
	}}})
	cc.SetActive(1)
	view.Advance(time.Second)
	view.Key(ui.Cmd, ui.KeyF)
	view.Type("索引")
	for _, theme := range []string{"light", "dark"} {
		app.Appearance = theme
		app.Refresh()
		view.Key(0, ui.KeyEnter)
		view.Advance(time.Second)
		file, err := os.Create(filepath.Join(dir, "find-"+theme+".png"))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(file, view.Image())
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindInConversationLongMessage(t *testing.T) {
	app, view := motionApp(t)
	defer view.Close()
	cc := app.C.(*controller.Controller)
	m := model.Message{ID: 1, Role: "assistant", Status: "completed", Content: "Start needle\n\n" + strings.Repeat("long reply\n\n", 65) + "Middle needle\n\n" + strings.Repeat("more lines\n\n", 65) + "Last needle\n\nEnd"}
	cc.SetThreads([]model.Thread{{ID: 1, HistoryLoaded: true, Messages: []model.Message{m}}})
	cc.SetActive(1)
	view.Advance(time.Second)
	view.Key(ui.Cmd, ui.KeyF)
	view.Type("needle")
	for _, name := range []string{"Start needle", "Middle needle", "Last needle", "Start needle"} {
		view.Advance(time.Second)
		if rect, ok := view.Find(name); !ok || rect.Y < 82 || rect.Y+rect.H > 560 {
			t.Fatalf("search for %q landed outside message viewport at %+v", name, rect)
		}
		view.Key(0, ui.KeyEnter)
	}
}

func TestFindInConversationPaletteAndStreaming(t *testing.T) {
	app, view := motionApp(t)
	defer view.Close()
	cc := app.C.(*controller.Controller)
	m := model.Message{ID: 1, Role: "assistant", Content: "[说明](https://example.com/target)\n\n结果"}
	cc.SetThreads([]model.Thread{{ID: 1, HistoryLoaded: true, Busy: true, Messages: []model.Message{m}}})
	cc.SetActive(1)
	view.Advance(time.Second)
	view.Key(ui.Cmd|ui.Shift, ui.KeyP)
	field := tr("Find in conversation")
	view.Type(field)
	view.Key(0, ui.KeyEnter)
	view.Advance(time.Second)
	if !view.Focused(field) {
		t.Fatal("search field lost focus after running command")
	}
	view.Type("target")
	if !view.HasExactText("0 / 0") {
		t.Fatal("matched an invisible link destination")
	}
	cc.Update(1, func(thread *model.Thread) { thread.Messages[0].Content += " target" })
	view.Advance(time.Second)
	if !view.HasExactText("1 / 1") || !view.Focused(field) {
		t.Fatal("streaming reply did not update search", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	if !view.HasText("结果 target") {
		t.Fatal("closing search restarted the streaming Markdown", view.Texts())
	}
}

func TestFindInConversationWideCode(t *testing.T) {
	app, view := motionApp(t)
	defer view.Close()
	cc := app.C.(*controller.Controller)
	line := strings.Repeat("x", 180) + " terminal"
	m := model.Message{ID: 1, Role: "assistant", Content: "```\n" + line + "\n```"}
	cc.SetThreads([]model.Thread{{ID: 1, HistoryLoaded: true, Messages: []model.Message{m}}})
	cc.SetActive(1)
	view.Advance(time.Second)
	view.Key(ui.Cmd, ui.KeyF)
	view.Type("terminal")
	view.Advance(time.Second)
	if r, ok := view.Find(line); !ok || r.X+r.W > 900 || r.X+r.W < 360 {
		t.Fatalf("last word not visible after horizontal search: %+v", r)
	}
}
