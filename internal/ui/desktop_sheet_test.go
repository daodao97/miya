package desktopui

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/controller"
)

func TestNativeSheetOptionsAndRender(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := controller.NewMirrorController()
	defer c.Cancel()
	app := NewChatAppWithController(c)

	closed := 0
	spec := nativeSheetSpec{
		Key:    "test-sheet",
		Title:  "Test Sheet",
		Width:  540,
		Height: 360,
		Open:   func() bool { return true },
		Close:  func() {},
		Content: func(close func()) {
			ui.Text("Sheet content")
			ui.Button("Done").OnClick(close)
		},
	}

	parent := new(mygo.Window)
	opts := app.nativeSheetOptions(parent, spec, func() { closed++ })
	if opts.Parent != parent || !opts.Modal || !opts.HideWindowButtons || opts.TitleBarStyle != mygo.TitleBarHidden || opts.Vibrancy != mygo.VibrancySheet || opts.Width != 540 || opts.Height != 360 {
		t.Fatalf("unexpected native sheet options: %+v", opts)
	}

	tt := ui.NewTester(func() { app.renderNativeSheet(spec, func() { closed++ }) }, float32(opts.Width), float32(opts.Height))
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("Sheet content") {
		t.Fatalf("expected sheet content to render, got %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if closed != 1 {
		t.Fatalf("expected Escape to trigger sheet close once, got %d", closed)
	}
	if err := tt.Click("Done"); err != nil {
		t.Fatalf("click Done: %v", err)
	}
	if closed != 2 {
		t.Fatalf("expected Done button to trigger sheet close, got %d", closed)
	}
}
