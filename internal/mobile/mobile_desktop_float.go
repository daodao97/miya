package mobile

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/textutil"
	"miya/internal/widgets"
)

type desktopFloatDock int

const (
	floatUndocked desktopFloatDock = iota
	floatDockedLeft
	floatDockedRight
)

const (
	desktopFloatMargin        float32 = 12
	desktopFloatDockTabW      float32 = 32
	desktopFloatDockTabH      float32 = 64
	desktopFloatDockHitW      float32 = 44
	desktopFloatDockExpandMin float32 = 28
	desktopFloatDockPullMax   float32 = 72
)

// desktopFloat is the in-app floating window of a minimized remote desktop.
// The lease stays open and the screen keeps refreshing, but no touch on the
// floating window reaches the Mac: tapping it restores the full page. Dragging
// it past either side edge docks it into a slim edge handle that taps or pulls
// back open.
type desktopFloat struct {
	placed     bool
	offset     ui.Point
	view       ui.Rect
	dock       desktopFloatDock
	dockY      float32
	expandFrom desktopFloatDock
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
	p.float.dock = floatUndocked
	p.float.expandFrom = floatUndocked
	p.keyboard, p.More, p.appSwitcher, p.moreKeys, p.focusText = false, false, false, false, false
	m.desktopEndLiveDrag(p, p.pointer.dragAt)
	p.pointer, p.text, p.modifier = desktopPointer{}, "", ""
	p.Queue = nil
	if p.stream != nil && p.streamCtx != nil && p.streamOptions {
		m.syncDesktopStreamOptions(p, true)
	} else if p.streamCtx != nil {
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
	p.float.dock = floatUndocked
	p.float.expandFrom = floatUndocked
	if m.Router().Path() != "/desktop" {
		m.Router().Push("/desktop")
	}
	if p.stream != nil && p.streamCtx != nil && p.streamOptions {
		m.syncDesktopStreamOptions(p, true)
	} else if p.frameStream && !p.Polling {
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

// desktopFloatSnapTarget chooses whether a released floating window docks into
// the left or right screen edge or settles against the nearest safe margin.
func desktopFloatSnapTarget(start, release, projected ui.Point, minX, maxX, dockLeftX, dockRightX, dockThreshold float32) (ui.Point, desktopFloatDock) {
	const edgeTol = 6
	const flickPast = 8
	y := projected.Y
	if release.X <= minX-dockThreshold ||
		(start.X <= minX+edgeTol && release.X < minX-flickPast && projected.X <= minX-dockThreshold) {
		return ui.Point{X: dockLeftX, Y: y}, floatDockedLeft
	}
	if release.X >= maxX+dockThreshold ||
		(start.X >= maxX-edgeTol && release.X > maxX+flickPast && projected.X >= maxX+dockThreshold) {
		return ui.Point{X: dockRightX, Y: y}, floatDockedRight
	}
	if projected.X-minX < maxX-projected.X {
		return ui.Point{X: minX, Y: y}, floatUndocked
	}
	return ui.Point{X: maxX, Y: y}, floatUndocked
}

// desktopFloatDockShouldExpand reports whether pulling a side-docked handle
// inward crossed the expand threshold.
func desktopFloatDockShouldExpand(side desktopFloatDock, restX float32, release, projected ui.Point) bool {
	switch side {
	case floatDockedLeft:
		return release.X >= restX+desktopFloatDockExpandMin || projected.X >= restX+desktopFloatDockExpandMin
	case floatDockedRight:
		return release.X <= restX-desktopFloatDockExpandMin || projected.X <= restX-desktopFloatDockExpandMin
	default:
		return false
	}
}

// desktopFloatView draws the floating window (or its side-docked handle) above every page.
func (m *App) desktopFloatView() {
	c := ui.Current()
	p := m.DesktopPage
	if p == nil || !p.Floating {
		return
	}
	f := &p.float
	type floatLayoutKey struct {
		hidden bool
		dock   desktopFloatDock
		size   ui.Size
		safe   safeArea
	}
	ui.Overlay(func() {
		dock := widgets.ValueSignal(&f.dock)
		ui.DynamicOn(func() floatLayoutKey {
			return floatLayoutKey{
				hidden: m.Router().Path() == "/desktop",
				dock:   dock.Get(),
				size:   c.Size().Get(),
				safe:   safeAreaOf(),
			}
		}, func(k floatLayoutKey) {
			if k.hidden {
				return
			}
			root, safe := ui.Rect{W: k.size.Width, H: k.size.Height}, k.safe
			if root.W <= 0 || root.H <= 0 {
				return
			}
			w, h := desktopFloatSize(p, root.W)
			f.view = ui.Rect{W: w, H: h}
			minX := safe.Left + desktopFloatMargin
			maxX := max(minX, root.W-safe.Right-desktopFloatMargin-w)
			minY := safe.Top + desktopFloatMargin
			maxY := max(minY, root.H-safe.Bottom-desktopFloatMargin-h)
			if !f.placed {
				f.offset, f.placed = ui.Point{X: maxX, Y: max(minY, maxY-96)}, true
			}
			if k.dock == floatUndocked {
				m.desktopFloatCardView(p, root, safe, w, h, minX, maxX, minY, maxY, dock)
			} else {
				m.desktopFloatDockView(p, root, safe, w, h, minX, maxX, minY, maxY, k.dock, dock)
			}
		})
	})
}

func (m *App) desktopFloatCardView(p *MobileDesktopPage, root ui.Rect, safe safeArea, w, h, minX, maxX, minY, maxY float32, dock *ui.Signal[desktopFloatDock]) {
	pal := m.Pal
	f := &p.float
	f.offset.X = desktopClamp(f.offset.X, minX, maxX)
	f.offset.Y = desktopClamp(f.offset.Y, minY, maxY)
	ended := p.Phase == "ended"
	label := tr("Remote desktop floating window. Tap to return; drag to move.")
	if ended {
		label = tr("Control session ended. Tap to close.")
	}
	dockLeftX := safe.Left + desktopFloatDockTabW - w
	dockRightX := root.W - safe.Right - desktopFloatDockTabW
	dockThreshold := min(float32(36), w*0.25)
	dockMinY := safe.Top + desktopFloatMargin
	dockMaxY := max(dockMinY, root.H-safe.Bottom-desktopFloatMargin-desktopFloatDockTabH)

	// Draggable owns the entire touch until release, even after the window
	// moves away from where the touch began. Its horizontal bounds extend
	// past the safe margins so pushing into either side edge slides the window
	// smoothly into the sidebar handle without rebuilding chat underneath.
	bounds := ui.Rect{X: dockLeftX, Y: minY, W: max(0, dockRightX-dockLeftX), H: max(0, maxY-minY)}
	offset := widgets.ValueSignal(&f.offset)
	dragging := ui.NewSignal(false)
	shown := ui.NewSignal(f.offset)
	dragStart := f.offset
	pendingDock := floatUndocked
	hapticCrossed := floatUndocked

	ui.Watch(shown.Get, func(at, _ ui.Point) {
		if !dragging.Peek() {
			hapticCrossed = floatUndocked
			return
		}
		var zone desktopFloatDock
		switch {
		case at.X <= minX-dockThreshold:
			zone = floatDockedLeft
		case at.X >= maxX+dockThreshold:
			zone = floatDockedRight
		}
		if zone != floatUndocked && zone != hapticCrossed {
			mobileFeedback(mygo.Haptics.Selection)
		}
		hapticCrossed = zone
	})

	window := ui.Column().Key("desktop-float").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(w), s.Height(h)).
		Label(label).OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			dragStart = offset.Peek()
			pendingDock = floatUndocked
			hapticCrossed = floatUndocked
		}
	}).Draggable(offset, ui.DraggableOptions{
		Bounds: &bounds, Rigid: true, Dragging: dragging, Shown: shown,
		Snap: func(projected ui.Point) ui.Point {
			target, side := desktopFloatSnapTarget(dragStart, offset.Peek(), projected, minX, maxX, dockLeftX, dockRightX, dockThreshold)
			pendingDock = side
			return target
		},
		OnSettle: func(at ui.Point) {
			if pendingDock == floatUndocked {
				return
			}
			side := pendingDock
			pendingDock = floatUndocked
			f.dockY = desktopClamp(at.Y+(h-desktopFloatDockTabH)/2, dockMinY, dockMaxY)
			f.expandFrom = floatUndocked
			mobileFeedback(mygo.Haptics.Light)
			dock.Set(side)
		},
	})

	expandFrom := f.expandFrom
	f.expandFrom = floatUndocked

	window.Children(func() {
		card := ui.Column().Key("desktop-float-card").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Radius(mobileRadiusCard), s.Overflow(s.Clip),
			s.Background(pal.surface), s.BorderWidth(0.5), s.BorderColor(pal.sep),
			s.Opacity(func() float32 {
				at := shown.Get()
				over := max(minX-at.X, at.X-maxX)
				if over <= 0 {
					return 1
				}
				t := desktopClamp(over/(w*0.55), 0, 1)
				return 1 - 0.22*t
			}),
		)
		card.Style(s.When(func() bool { return !dragging.Get() }, s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.32)})))

		// Expanding from a side edge glides the window smoothly back out from
		// that edge; minimizing from the full desktop page settles from a
		// slightly larger scale like iOS Picture in Picture.
		var slideX float32
		switch expandFrom {
		case floatDockedLeft:
			slideX = -(w - desktopFloatDockTabW)
		case floatDockedRight:
			slideX = w - desktopFloatDockTabW
		}
		if slideX != 0 {
			widgets.EnterPose(card, s.Transform{X: slideX}, widgets.SpringSheet)
		} else {
			widgets.EnterPose(card, s.Transform{Scale: 1.08}, widgets.SpringSheet)
		}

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
		closeBtn := m.phoneButton().Style(s.Position(s.Absolute), s.Left(w-44), s.Top(0), s.Width(44), s.Height(44), s.Padding(0), s.Justify(s.Center), s.Align(s.Center), s.ZIndex(1)).Label(tr("End remote desktop"))
		if slideX != 0 {
			widgets.EnterPose(closeBtn, s.Transform{X: slideX}, widgets.SpringSheet)
		}
		closeBtn.Children(func() {
			ui.Row().Style(s.Width(24), s.Height(24), s.Radius(12), s.Background(s.RGBA(0, 0, 0, 0.58)), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				widgets.Icon("x", 14, s.RGB(255, 255, 255))
			})
		})
		closeBtn.OnClick(func() {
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
}

func (m *App) desktopFloatDockView(p *MobileDesktopPage, root ui.Rect, safe safeArea, w, h, minX, maxX, minY, maxY float32, side desktopFloatDock, dock *ui.Signal[desktopFloatDock]) {
	pal := m.Pal
	f := &p.float
	dockMinY := safe.Top + desktopFloatMargin
	dockMaxY := max(dockMinY, root.H-safe.Bottom-desktopFloatMargin-desktopFloatDockTabH)
	y := desktopClamp(f.dockY, dockMinY, dockMaxY)
	f.dockY = y

	var restX, hitW, pillW, enterX float32
	var dockBounds ui.Rect
	var alignAttr s.Attr
	var pillRadius s.Attr
	var pillPad s.Attr
	var glyph string
	if side == floatDockedLeft {
		hitW = safe.Left + desktopFloatDockHitW
		pillW = safe.Left + desktopFloatDockTabW
		restX = 0
		enterX = -12
		alignAttr = s.Align(s.Start)
		pillRadius = s.Radius(0, mobileRadiusCard, mobileRadiusCard, 0)
		pillPad = s.Padding(0, 0, 0, safe.Left)
		glyph = "chevron-right"
		dockBounds = ui.Rect{X: 0, Y: dockMinY, W: desktopFloatDockPullMax, H: max(0, dockMaxY-dockMinY)}
	} else {
		hitW = safe.Right + desktopFloatDockHitW
		pillW = safe.Right + desktopFloatDockTabW
		restX = root.W - hitW
		enterX = 12
		alignAttr = s.Align(s.End)
		pillRadius = s.Radius(mobileRadiusCard, 0, 0, mobileRadiusCard)
		pillPad = s.Padding(0, safe.Right, 0, 0)
		glyph = "chevron-left"
		dockBounds = ui.Rect{X: max(0, restX-desktopFloatDockPullMax), Y: dockMinY, W: desktopFloatDockPullMax, H: max(0, dockMaxY-dockMinY)}
	}

	tabOffset := ui.NewSignal(ui.Point{X: restX, Y: y})
	dragging := ui.NewSignal(false)
	shouldExpand := false
	expandY := y

	expand := func(atY float32) {
		f.dockY = desktopClamp(atY, dockMinY, dockMaxY)
		targetX := minX
		if side == floatDockedRight {
			targetX = maxX
		}
		f.offset = ui.Point{
			X: targetX,
			Y: desktopClamp(f.dockY-(h-desktopFloatDockTabH)/2, minY, maxY),
		}
		f.expandFrom = side
		mobileFeedback(mygo.Haptics.Light)
		dock.Set(floatUndocked)
	}

	handle := ui.Column().Key("desktop-float-dock").Style(
		s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(hitW), s.Height(desktopFloatDockTabH),
		alignAttr, s.Justify(s.Center),
	).Label(tr("Remote desktop docked to edge. Tap to expand.")).OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			shouldExpand = false
		}
	}).Draggable(tabOffset, ui.DraggableOptions{
		Bounds: &dockBounds, Rigid: true, Dragging: dragging,
		Snap: func(projected ui.Point) ui.Point {
			release := tabOffset.Peek()
			if desktopFloatDockShouldExpand(side, restX, release, projected) {
				shouldExpand = true
				expandY = projected.Y
				return ui.Point{X: release.X, Y: projected.Y}
			}
			shouldExpand = false
			f.dockY = desktopClamp(projected.Y, dockMinY, dockMaxY)
			return ui.Point{X: restX, Y: f.dockY}
		},
		OnDragEnd: func(ui.Point) {
			if shouldExpand {
				shouldExpand = false
				expand(expandY)
			}
		},
	})

	handle.Children(func() {
		shadowColor := s.RGBA(0, 0, 0, 0.16)
		shadowY, shadowBlur := float32(4), float32(14)
		if m.Dark {
			shadowColor = s.RGBA(0, 0, 0, 0.45)
			shadowY, shadowBlur = 6, 18
		}
		pill := ui.Column().Key("desktop-float-dock-pill").Style(
			s.Width(pillW), s.Height(s.Fill), pillPad, pillRadius, s.Overflow(s.Clip),
			s.Background(m.composerSurface()), s.BorderWidth(0.5), s.BorderColor(pal.sep),
			s.Align(s.Center), s.Justify(s.Center), s.Gap(5),
			s.Pressed(s.Background(m.raised())), widgets.HoverColors,
		)
		pill.Style(s.When(func() bool { return !dragging.Get() }, s.Shadow(s.BoxShadow{Y: shadowY, Blur: shadowBlur, Color: shadowColor})))
		widgets.EnterPose(pill, s.Transform{X: enterX}, widgets.SpringQuick)
		pill.Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(func() s.Color {
				m.revision().Get()
				switch {
				case p.Phase == "ended":
					return pal.muted
				case p.Phase == "error" || p.Phase == "paused" || p.Unlock.Locked:
					return pal.warn
				default:
					return pal.ok
				}
			}))
			widgets.Icon(glyph, 18, pal.ink)
		})
	})

	handle.OnClick(func() {
		expand(tabOffset.Peek().Y)
	})
}
