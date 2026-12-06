package desktopui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/locales"
)

func TestCommandPaletteVirtualizesAndKeepsKeyboardNavigation(t *testing.T) {
	app, view := motionApp(t)
	cc := app.C.(*controller.Controller)
	threads := make([]model.Thread, 200)
	for i := range threads {
		threads[i] = model.Thread{ID: i + 1, Title: fmt.Sprintf("Palette fixture %03d", i), LastActivityAt: int64(len(threads) - i)}
	}
	cc.SetThreads(threads)
	app.openCommandPalette()
	view.Frame()
	view.Type("palette fixture")
	p := &app.CommandPalette
	if len(p.matches) != len(threads) {
		t.Fatalf("got %d matches, want %d", len(p.matches), len(threads))
	}
	first, last := p.list.Visible()
	if first != 0 || last < 0 || last >= 20 {
		t.Fatalf("unexpected built rows %d through %d for %d matches", first, last, len(threads))
	}
	for range 24 {
		view.Key(0, ui.KeyDown)
	}
	first, last = p.list.Visible()
	if p.selected != 24 || first == 0 || first > p.selected || last < p.selected {
		t.Fatalf("selection %d with visible rows %d through %d", p.selected, first, last)
	}
	view.Key(0, ui.KeyEscape)
	if p.Open {
		t.Fatal("Escape left the command palette open")
	}
}

func TestCommandPaletteUpdatesAndRunsAFilteredCommand(t *testing.T) {
	app, view := motionApp(t)
	cc := app.C.(*controller.Controller)
	cc.SetThreads([]model.Thread{{ID: 1, Title: "Quasar note"}})
	app.openCommandPalette()
	view.Frame()
	view.Type("quasar")
	p := &app.CommandPalette
	if len(p.matches) != 1 || p.matches[0].id != "thread:1" {
		t.Fatalf("unexpected results for quasar: %+v", p.matches)
	}
	cc.SetThreads([]model.Thread{{ID: 1, Title: "Renamed note"}})
	view.Frame()
	if len(p.matches) != 0 {
		t.Fatal("a renamed conversation still matches the old title")
	}

	app.openCommandPalette()
	view.Frame()
	view.Type("open sklls")
	if len(p.matches) != 1 || p.matches[0].id != "skills" {
		t.Fatalf("unexpected results for abbreviated command: %+v", p.matches)
	}
	view.Key(0, ui.KeyEnter)
	if p.Open || app.Section != "Skills" {
		t.Fatalf("Enter did not open Skills: palette open = %v, section = %q", p.Open, app.Section)
	}

	app.openCommandPalette()
	view.Frame()
	view.Type("open automations")
	if err := view.Click(tr("Open automations")); err != nil {
		t.Fatal(err)
	}
	if p.Open || app.Section != "Automations" {
		t.Fatalf("click did not open Automations: palette open = %v, section = %q", p.Open, app.Section)
	}
}

func TestCommandPaletteBilingualSearchMatchesEnglishAndChinese(t *testing.T) {
	t.Cleanup(func() { locales.SetCurrent("en") })

	app, view := motionApp(t)
	view.SetLocale("zh-Hans")
	hasMatch := func(query, wantID string) bool {
		app.openCommandPalette()
		view.Frame()
		view.Type(query)
		for _, item := range app.CommandPalette.matches {
			if item.id == wantID {
				return true
			}
		}
		return false
	}

	if !hasMatch("open automations", "automations") {
		t.Fatal("English query failed to match automations command under zh-Hans locale")
	}
	if !hasMatch(tr("Open automations"), "automations") {
		t.Fatalf("Chinese query %q failed to match automations command", tr("Open automations"))
	}
	if !hasMatch("open skills", "skills") || !hasMatch(tr("Open skills"), "skills") {
		t.Fatalf("bilingual search failed for skills command (%q)", tr("Open skills"))
	}
}
