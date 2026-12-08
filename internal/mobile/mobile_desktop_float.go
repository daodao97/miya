package mobile

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/textutil"
	"miya/internal/widgets"
)

// desktopFloat is the in-app floating window of a minimized remote desktop.
// The lease stays open and the screen keeps refreshing, but no touch on the
// floating window reaches the Mac: tapping it restores the full page.
type desktopFloat struct {
	placed bool
	offset ui.Point
	view   ui.Rect
}

// DesktopFloatPollInterval slows the screen refresh while minimized.
const DesktopFloatPollInterval = time.Second

// DesktopMinimize leaves the remote desktop page for the previous one and
// keeps the session in a floating window.
func (m *App) DesktopMinimize(p *MobileDesktopPage) {
	if p == nil || m.DesktopPage != p || p.Phase == "ended" {
		return
	}
	defer m.Refresh()
	p.Floating = true
	p.keyboard, p.More, p.appSwitcher, p.moreKeys, p.focusText = false, false, false, false, false
	m.desktopEndLiveDrag(p, p.pointer.dragAt)
	p.pointer, p.text, p.modifier = desktopPointer{}, "", ""
	p.Queue = nil
	if p.streamCtx != nil {
		p.stopStreaming()
		m.DesktopPoll(p)
	}
	if m.Router().Path() == "/desktop" {
		m.Router().Back()
	}
}

// DesktopRestore brings a floating session back to its full page.
func (m *App) DesktopRestore(p *MobileDesktopPage) {
	if p == nil || m.DesktopPage != p || !p.Floating {
		return
	}
	defer m.Refresh()
	p.Floating = false
	if m.Router().Path() != "/desktop" {
		m.Router().Push("/desktop")
	}
	if p.frameStream && !p.Polling {
		m.DesktopPoll(p)
	}
}

// desktopFloatSize keeps the frame's aspect inside a small window.
func desktopFloatSize(p *MobileDesktopPage, rootW float32) (float32, float32) {
	w := desktopClamp(rootW*0.42, 120, 220)
	aspect := float32(1.6)
	if p.Image != nil {
		if iw, ih := ui.ImageSize(p.Image); iw > 0 && ih > 0 {
			aspect = desktopClamp(iw/ih, 0.6, 2.4)
		}
	}
	return w, w / aspect
}

// desktopFloatView draws the floating window above every page.
func (m *App) desktopFloatView() {
	c := ui.Current()
	p := m.DesktopPage
	if p == nil || !p.Floating || m.Router().Path() == "/desktop" {
		return
	}
	size := c.Size().Get()
	root, safe, pal := ui.Rect{W: size.Width, H: size.Height}, safeAreaOf(), m.Pal
	if root.W <= 0 || root.H <= 0 {
		return
	}
	w, h := desktopFloatSize(p, root.W)
	f := &p.float
	f.view = ui.Rect{W: w, H: h}
	const margin = 12
	minX, maxX := safe.Left+margin, root.W-safe.Right-margin-w
	minY, maxY := safe.Top+margin, root.H-safe.Bottom-margin-h
	if !f.placed {
		f.offset, f.placed = ui.Point{X: maxX, Y: max(minY, maxY-96)}, true
	}
	ended := p.Phase == "ended"
	ui.Overlay(func() {
		label := tr("Remote desktop floating window. Tap to return; drag to move.")
		if ended {
			label = tr("Control session ended. Tap to close.")
		}
		// Draggable owns the entire touch until release, even after the window
		// moves away from where the touch began. Its transform also moves the
		// close button and lets the edge spring settle without rebuilding chat.
		bounds := ui.Rect{X: minX, Y: minY, W: max(0, maxX-minX), H: max(0, maxY-minY)}
		dragging := ui.NewSignal(false)
		window := ui.Column().Key("desktop-float").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(w), s.Height(h)).
			Label(label).Draggable(widgets.ValueSignal(&f.offset), ui.DraggableOptions{
			Bounds: &bounds, Rigid: true, Dragging: dragging,
			Snap: func(at ui.Point) ui.Point {
				if at.X-minX < maxX-at.X {
					at.X = minX
				} else {
					at.X = maxX
				}
				return at
			},
		})
		window.Children(func() {
			card := ui.Column().Key("desktop-float-card").Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(mobileRadiusCard), s.Overflow(s.Clip), s.Background(pal.surface), s.BorderWidth(0.5), s.BorderColor(pal.sep))
			card.Style(s.When(func() bool { return !dragging.Get() }, s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.32)})))

			// It settles into its corner from a little larger as it fades
			// in, as a picture in picture does; the finger moves the window
			// around it (Draggable), which nothing here animates.
			widgets.EnterPose(card, s.Transform{Scale: 1.08}, widgets.SpringSheet)
			card.Children(func() {
				if p.Image != nil && !ended {
					ui.Image(func() ui.ImageSource { return p.Image }).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(8), s.Gap(6), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					switch {
					case ended:
						widgets.Icon("device-desktop", 22, pal.muted)
						ui.Text(tr("Control session ended")).Style(s.FontSize(m.Font(12)), s.TextColor(pal.muted), s.TextAlign(s.Center), s.MaxLines(2))
					case p.Phase == "error" || p.Phase == "paused" && !p.Busy:
						ui.Text(textutil.FirstNonEmpty(p.Title, tr("Connection incomplete"))).Style(s.FontSize(m.Font(12)), s.TextColor(pal.muted), s.TextAlign(s.Center), s.MaxLines(2))
					default:
						if !p.Unlock.Locked {
							ui.Spinner()
						}
						ui.Text(textutil.FirstNonEmpty(p.Status, p.Title)).Style(s.FontSize(m.Font(12)), s.TextColor(pal.muted), s.TextAlign(s.Center), s.MaxLines(2))
					}
				})
			})
			// A separate hit target keeps a close-button press from dragging. It
			// sits neatly inside the top-right corner like iOS Picture in Picture.
			close := m.phoneButton().Style(s.Position(s.Absolute), s.Left(w-44), s.Top(0), s.Width(44), s.Height(44), s.Padding(0), s.Justify(s.Center), s.Align(s.Center), s.ZIndex(1)).Label(tr("End remote desktop"))
			close.Children(func() {
				ui.Row().Style(s.Width(24), s.Height(24), s.Radius(12), s.Background(s.RGBA(0, 0, 0, 0.58)), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
					widgets.Icon("x", 14, s.RGB(255, 255, 255))
				})
			})
			close.OnClick(func() {
				defer m.Refresh()
				m.CloseDesktopPage(false)
			})
		})
		window.OnClick(func() {
			defer m.Refresh()
			if ended {
				m.CloseDesktopPage(false)
			} else {
				m.DesktopRestore(p)
			}
		})
	})
}
