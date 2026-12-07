//go:build darwin && !ios

package integration

import (
	"bytes"
	"flag"
	"fmt"
	"image/jpeg"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"miya/internal/desktop"
)

var nativeQAText = ui.NewSignal("") // UI thread only

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
var nativeQAScroll = ui.NewScrollState()
var nativeQAScrollRect ui.Rect
var nativeQAWindow *mygo.Window
var nativeQAAction atomic.Int32

func TestMain(m *testing.M) {
	if os.Getenv("MIYA_DESKTOP_QA_DIR") == "" {
		os.Exit(m.Run())
	}
	_ = flag.Set("test.run", "^TestDesktopNativeQA$")
	_ = flag.Set("test.v", "true")
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{Title: "Miya Desktop QA", Width: 600, Height: 400, Content: ui.View(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(16)).Children(func() {
				ui.Text("Remote desktop input fixture").Style(s.FontSize(22))
				// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep nativeQAText in a *ui.Signal and pass it
				ui.TextArea(nativeQAText).Placeholder("Disposable test input").Style(s.Grow(1), s.Width(s.Fill)).Label("QA input")
				list := ui.ScrollView().Style(s.Width(s.Fill), s.Height(80), s.NoShrink(true)).TrackScroll(nativeQAScroll)
				nativeQAScrollRect = list.Bounds()
				list.Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Children(func() {
						for i := range 20 {
							ui.Textf("Scroll row %d", i).Style(s.Height(24), s.NoShrink(true))
						}
					})
				})
				ui.Button("QA action").OnClick(func() { nativeQAAction.Add(1) })
			})
		})})
		nativeQAWindow = w
		w.OnFirstFrame(func() { go func() { os.Exit(m.Run()) }() })
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Opt in: every event is directed to the disposable window in this process.
func TestDesktopNativeQA(t *testing.T) {
	if os.Getenv("MIYA_DESKTOP_QA_DIR") == "" {
		t.Skip("opt-in real window input")
	}
	waitFor := func(what string, check func() bool) {
		t.Helper()
		guard := time.NewTimer(time.Minute)
		defer guard.Stop()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for !check() {
			select {
			case <-guard.C:
				t.Fatalf("%s did not happen", what)
			case <-tick.C:
			}
		}
	}
	var window desktop.Window
	waitFor("fixture window", func() bool {
		ws, err := desktop.Windows()
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range ws {
			if w.PID == os.Getpid() && w.Title == "Miya Desktop QA" {
				window = w
				return true
			}
		}
		return false
	})
	nativeQAWindow.Focus()
	waitFor("fixture focus", func() bool { return nativeQAWindow.IsFocused() })
	send := func(in desktop.Input) {
		t.Helper()
		if err := desktop.SendWindowInput(window, in); err != nil {
			t.Fatal(err)
		}
	}
	send(desktop.Input{Kind: "click", X: 0.5, Y: 0.5})
	const text = "purego input: 你好 👋 surrogate pairs and a second chunk"
	send(desktop.Input{Kind: "text", Text: text})
	waitFor("Unicode text input", func() bool {
		var got string
		mygo.RunOnMain(func() { got = nativeQAText.Peek() })
		return got == text
	})
	t.Log("window click and multi-chunk Unicode input verified")
	send(desktop.Input{Kind: "key", Key: "a", Modifier: "command"})
	send(desktop.Input{Kind: "text", Text: "replacement verified"})
	waitFor("command-key selection", func() bool {
		var got string
		mygo.RunOnMain(func() { got = nativeQAText.Peek() })
		return got == "replacement verified"
	})
	d, err := desktop.WindowDialog(window)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Title+d.Message, "replacement verified") {
		t.Fatal("editable contents read as dialog text")
	}
	found := false
	for _, a := range d.Actions {
		if a.Label == "QA action" {
			found = true
		}
	}
	if !found {
		t.Fatal("fixture action missing")
	}
	if err := desktop.PressWindowAction(window, "QA action"); err != nil {
		t.Fatal(err)
	}
	waitFor("AX button action", func() bool { return nativeQAAction.Load() == 1 })
	t.Log("command key, dialog isolation and AX button press verified")
	var scrollX, scrollY float64
	mygo.RunOnMain(func() {
		content, frame := nativeQAWindow.ContentBounds(), nativeQAWindow.Bounds()
		r := nativeQAScrollRect
		scrollX = (float64(content.X-frame.X) + float64(r.X+r.W/2)) / float64(frame.Width-1)
		scrollY = (float64(content.Y-frame.Y) + float64(r.Y+r.H/2)) / float64(frame.Height-1)
	})
	t.Logf("native scroll point: %.3f, %.3f", scrollX, scrollY)
	send(desktop.Input{Kind: "scroll", X: scrollX, Y: scrollY, DeltaY: -80})
	waitFor("native list scroll", func() bool {
		var offset float32
		mygo.RunOnMain(func() { offset = nativeQAScroll.Y() })
		return offset > 0
	})
	t.Log("native wheel event scrolled the fixture list")

	b, err := desktop.CaptureWindow(window)
	if err != nil {
		t.Fatal(err)
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("MIYA_DESKTOP_QA_DIR")+"/fixture.jpg", b, 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture JPEG: %dx%d, %d bytes", config.Width, config.Height, len(b))
}
