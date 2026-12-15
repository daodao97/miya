package mobile

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/remote"
)

func TestDesktopSaverCapsFramesAndKeepsFloatingPointer(t *testing.T) {
	p := &MobileDesktopPage{DataSaver: true, Trackpad: true}
	want := desktop.FrameOptions{MaxEdge: 1280, Quality: 72, HideCursor: true, DataSaver: true}
	for _, options := range []func() desktop.FrameOptions{p.frameOptions, p.streamFrameOptions} {
		if got := options(); got != want {
			t.Fatalf("before layout: got %+v, want %+v", got, want)
		}
	}
	p.View, p.Zoom, p.frameScale = ui.Rect{W: 390, H: 740}, 4, 3
	p.Image = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 160, 90)))
	if p.frameOptions() != want || p.streamFrameOptions() != want {
		t.Fatal("zoom escaped data saver limits")
	}
	p.Floating, p.float.view = true, ui.Rect{W: 160, H: 90}
	p.frameQuality.reduction = len(desktopFrameLevels) - 1
	if got := p.frameOptions(); got.HideCursor || got.MaxEdge != control.MinFrameEdge || got.Quality != 55 || !got.DataSaver {
		t.Fatalf("floating preview must retain the host pointer and respect a lower adaptive request: %+v", got)
	}
}

func TestDesktopQualityControl(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.DataDir = t.TempDir()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	m.Router().Transition = ui.PageNone
	m.Router().Push("/desktop")
	p := m.newDesktopPage(&remote.Conn{}, "test")
	defer p.Cancel()
	p.Active, p.Phase, p.streamOptions = true, "live", true
	p.stream, p.streamCtx, p.streamOptsCh = &control.FrameStream{}, p.Ctx, make(chan desktop.FrameOptions, 1)
	p.Image = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 160, 90)))
	snapshot := os.Getenv("MIYA_SNAPSHOT")
	if snapshot != "" {
		raw, err := os.ReadFile("../../assets/readme/hero.png")
		if err != nil {
			t.Fatal(err)
		}
		p.Image, err = ui.DecodeImage(raw)
		if err != nil {
			t.Fatal(err)
		}
	}
	m.DesktopPage = p
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.SetExtendIntoSafeArea(true)
	tt.SetInsets(47, 0, 34, 0)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	tt.Advance(time.Second)
	arrow := tt.Image()
	p.cursorShape = "pointer"
	m.Refresh()
	tt.Frame()
	if bytes.Equal(tt.Image().Pix, arrow.Pix) {
		t.Fatal("a cursor-only notification did not update a static image")
	}
	save := func(name string) {
		t.Helper()
		if snapshot == "" {
			return
		}
		file, err := os.Create(filepath.Join(snapshot, "desktop-quality-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	click(tr("More options"))
	save("light")
	if box, ok := tt.Find(tr("Data Saver")); !ok || box.W < 44 || box.H < 44 || box.Y+box.H > 844-34 {
		t.Fatalf("quality control missing, undersized or clipped: %+v", box)
	}
	click(tr("Data Saver"))
	if !p.DataSaver || !control.ReadPrefs(m.desktopPrefsFile()).DataSaver || !p.lastStreamOpts.DataSaver || !p.lastStreamOpts.HideCursor {
		t.Fatalf("setting was not applied and persisted: %+v", p.lastStreamOpts)
	}
	again := m.newDesktopPage(&remote.Conn{}, "test")
	defer again.Cancel()
	if !again.DataSaver {
		t.Fatal("reopening the page lost the data saver setting")
	}
	click(tr("Switch control mode, currently ") + tr("Trackpad"))
	if p.Trackpad || p.lastStreamOpts.HideCursor || !p.lastStreamOpts.DataSaver {
		t.Fatalf("switch to direct touch did not restore the remote cursor: %+v", p.lastStreamOpts)
	}
	tt.SetDark(true)
	tt.SetLocale("zh-Hans")
	tt.Advance(time.Second)
	save("dark")
	click(tr("Auto"))
	if p.DataSaver || control.ReadPrefs(m.desktopPrefsFile()).DataSaver || p.lastStreamOpts.DataSaver || p.lastStreamOpts.Quality != 90 {
		t.Fatalf("failed to return to auto: %+v", p.lastStreamOpts)
	}
	tt.SetLocale("en")
}

func TestDesktopCursorShapes(t *testing.T) {
	render := func(shape string) []byte {
		tt := ui.NewTester(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).DrawOver(func(painter *ui.Painter, _ ui.Rect) { drawDesktopCursor(painter, shape, 20, 16) })
		}, 44, 44)
		tt.Frame()
		return tt.Image().Pix
	}
	var seen [][]byte
	for _, shape := range []string{"default", "pointer", "text", "crosshair", "resize-horizontal", "resize-vertical"} {
		im := render(shape)
		for _, prior := range seen {
			if bytes.Equal(im, prior) {
				t.Fatalf("shape %q did not render distinctly", shape)
			}
		}
		seen = append(seen, im)
	}
	if !bytes.Equal(render("unknown"), seen[0]) {
		t.Fatal("unsupported shape did not fall back to the arrow")
	}
}
