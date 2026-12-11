package mobile

import (
	"image"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
)

func TestDrawerThreadTitleOmitsEllipsis(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	longTitle := strings.Repeat("很长的手机端侧边抽屉会话标题测试", 3)
	m := NewMobileApp()
	m.ApplyPalette(false)
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	th := model.Thread{ID: 1, ServerID: "t1", Agent: "claude-code", Title: longTitle}
	m.State = phoneproto.State{
		Projects: []model.ProjectSnapshot{{
			Name:    "miya",
			Path:    "/p",
			Current: true,
			Threads: []model.Thread{th},
		}},
	}
	m.ExpandedProject, m.projectsExpanded = "/p", true
	m.Menu = true

	// Verify the drawer renders the thread on a single line in the real view.
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	tt.Frame()
	tt.Advance(time.Second)
	row, ok := tt.Find(longTitle)
	if !ok {
		t.Fatal("missing drawer thread row")
	}
	if row.H > 56 {
		t.Fatalf("drawer thread row wrapped unexpectedly: height=%.1f", row.H)
	}

	// Render drawerThread at (0, 0) alongside explicit "…" vs " " references
	// at the exact same box and font color to confirm no "…" is drawn.
	w, h := float32(280), float32(48)
	actualT := ui.NewTester(func() {
		ui.Box().Style(s.Width(w), s.Height(h), s.Background(m.Pal.Drawer), s.TextColor(m.Pal.ink)).Children(func() {
			m.drawerThread(func() model.Thread { return th })
		})
	}, w, h)
	actualT.Frame()
	actual := actualT.Image()

	renderRef := func(ellipsis string) *image.RGBA {
		ref := ui.NewTester(func() {
			ui.Row().Style(s.Width(w), s.Height(h), s.Align(s.Center), s.Padding(0, 10), s.Gap(10), s.Background(m.Pal.Drawer), s.TextColor(m.Pal.ink)).Children(func() {
				ui.Box().Style(s.Width(18), s.Height(18), s.NoShrink(true))
				ui.Text(longTitle).Style(s.FontSize(m.Font(16)), s.FontWeight(400), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis(ellipsis))
				ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true))
			})
		}, w, h)
		ref.Frame()
		return ref.Image()
	}
	withDots := renderRef("…")
	withoutDots := renderRef(" ")
	if string(withDots.Pix) == string(withoutDots.Pix) {
		t.Fatal("expected space ellipsis to differ visually from '…'")
	}

	diff := func(ref *image.RGBA) int {
		n := 0
		for y := 4; y < int(h)-4; y++ {
			for x := int(w) - 60; x < int(w)-26; x++ {
				if actual.RGBAAt(x, y) != ref.RGBAAt(x, y) {
					n++
				}
			}
		}
		return n
	}
	if dNo, dDots := diff(withoutDots), diff(withDots); dNo != 0 || dDots == 0 {
		t.Fatalf("drawer title trailing pixels did not match no-ellipsis rendering (diffNoEllipsis=%d, diffEllipsis=%d)", dNo, dDots)
	}
}
