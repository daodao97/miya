package mobile

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (p *MobileDesktopPage) InvalidateTarget() {
	p.stopStreaming()
	p.nextPoll++
	p.targetRevision++
	p.Active, p.Image, p.Queue, p.actionsFresh, p.More = false, nil, nil, false, false
	p.appSwitcher, p.appSwitcherLoading, p.runningErr = false, false, ""
	p.Polling, p.Sending, p.actionsBusy = false, false, false
	p.streamState, p.streamRetryAt, p.pollRecoverStreak = desktopStreamState{}, time.Time{}, 0
	p.virtualResizeBusy, p.wantVirtualW, p.wantVirtualH = false, 0, 0
	p.cursorShape = ""
	p.frameQuality = desktopFrameQuality{}
	p.pointer = desktopPointer{}
	p.lastTap, p.Taps = time.Time{}, nil
	p.scrollX, p.scrollY = 0, 0
	p.gesture = desktopGesture{}
	p.pendingLaunchApp = nil
}

func desktopDisplayTitle(display desktop.Display, number int) string {
	title := fmt.Sprintf(tr("Desktop %d"), number)
	title += " · " + textutil.FirstNonEmpty(display.Name, tr("Unnamed display"))
	return title
}

func (p *MobileDesktopPage) displayTitle() string {
	for i, display := range p.Displays {
		if display.ID == p.Display.ID && display.UUID == p.Display.UUID {
			return desktopDisplayTitle(p.Display, i+1)
		}
	}
	return textutil.FirstNonEmpty(p.Display.Name, tr("Full desktop"))
}

func (m *App) DesktopPresentDisplays(p *MobileDesktopPage, displays []desktop.Display) {
	p.InvalidateTarget()
	p.Displays, p.PickerTab, p.appStatus = displays, 2, ""
	m.DesktopStage(p, "picker", tr("Full desktop"), "", false)
}

func (m *App) desktopChooseDisplays(p *MobileDesktopPage) {
	if !p.Pickable || !p.DisplaysAvailable {
		return
	}
	p.InvalidateTarget()
	p.PickerTab, p.appStatus = 2, ""
	m.DesktopStage(p, "picker", tr("Full desktop"), "", true)
	m.desktopDo(p, func(ctx context.Context) func() {
		displays, err := p.Client.Displays(ctx)
		return func() {
			p.Busy = false
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			if err != nil {
				p.appStatus = tr("Unable to load desktops") + ": " + err.Error()
				return
			}
			p.Displays = displays
		}
	})
}

func (m *App) DesktopSelectDisplay(p *MobileDesktopPage, display desktop.Display) {
	if !p.Pickable || !p.DisplaysAvailable || display.ID == 0 {
		return
	}
	p.InvalidateTarget()
	m.DesktopStage(p, "connecting", tr("Opening desktop"), display.Name, true)
	m.desktopDo(p, func(ctx context.Context) func() {
		// An earlier capture may still occupy the server's capture path.
		var selected desktop.Display
		var err error
		for deadline := time.Now().Add(6 * time.Second); ; {
			selected, err = p.Client.SelectDisplay(ctx, display)
			if control.Status(err) != 429 || !time.Now().Before(deadline) || !control.Wait(ctx, 250*time.Millisecond) {
				break
			}
		}
		return func() {
			if err != nil {
				if control.Status(err) == 410 {
					m.DesktopFinish(p, err.Error())
					return
				}
				m.DesktopPresentDisplays(p, p.Displays)
				p.appStatus = err.Error()
				return
			}
			p.Display, p.Window, p.WindowOnly = selected, desktop.Window{}, false
			p.Zoom, p.PanX, p.panY = 1, 0, 0
			p.actions, p.actionsFresh = control.Actions{}, false
			m.desktopStart(p)
		}
	})
}

func (p *MobileDesktopPage) canCreateVirtualDisplay() bool {
	return p.Pickable && p.DisplaysAvailable && p.VirtualDisplayAvailable &&
		!slices.ContainsFunc(p.Displays, func(d desktop.Display) bool { return d.Virtual })
}

// Use logical points, keeping enough width for desktop controls on phones
// while limiting the size of the backing buffer on tablets and split views.
func phoneDisplaySize(view ui.Rect) (int, int) {
	short, long := min(view.W, view.H), max(view.W, view.H)
	if short <= 0 {
		return 0, 0
	}
	ratio := float64(long) / float64(short)
	// Narrow portrait modes can be registered as a 1x desktop by
	// WindowServer even when the descriptor requested HiDPI.
	shortEdge := max(800, min(900, float64(max(800, short)), 1920/ratio))
	shortPoints := int(math.Round(shortEdge/2)) * 2
	longPoints := min(1920, int(math.Round(shortEdge*ratio/2))*2)
	if view.W > view.H {
		return longPoints, shortPoints
	}
	return shortPoints, longPoints
}

func (m *App) desktopCreateVirtualDisplay(p *MobileDesktopPage) {
	if p.Busy || p.Phase != "picker" || p.PickerTab != 2 || !p.canCreateVirtualDisplay() {
		return
	}
	width, height := phoneDisplaySize(p.View)
	if width == 0 || height == 0 {
		return
	}
	p.Busy, p.appStatus = true, ""
	revision := p.targetRevision
	m.desktopDo(p, func(ctx context.Context) func() {
		display, err := p.Client.CreateVirtualDisplay(ctx, width, height)
		return func() {
			if revision != p.targetRevision {
				return
			}
			p.Busy = false
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			if err != nil || !display.Virtual || display.ID == 0 || display.UUID == "" {
				p.appStatus = tr("Unable to create a phone display.")
				if err != nil {
					p.appStatus += " " + err.Error()
				}
				return
			}
			p.Displays = append(p.Displays, display)
			m.DesktopSelectDisplay(p, display)
		}
	})
}

func (m *App) desktopAutoOpenPhoneDisplay(p *MobileDesktopPage, displays []desktop.Display) {
	for _, d := range displays {
		if d.Virtual {
			m.DesktopSelectDisplay(p, d)
			return
		}
	}
	width, height := phoneDisplaySize(p.View)
	if width == 0 || height == 0 {
		if len(displays) == 1 {
			m.DesktopSelectDisplay(p, displays[0])
		} else {
			m.DesktopPresentDisplays(p, displays)
		}
		return
	}
	revision := p.targetRevision
	m.DesktopStage(p, "connecting", tr("Opening desktop"), tr("Create a display for this phone"), true)
	m.desktopDo(p, func(ctx context.Context) func() {
		display, err := p.Client.CreateVirtualDisplay(ctx, width, height)
		return func() {
			if revision != p.targetRevision {
				return
			}
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			if err != nil || !display.Virtual || display.ID == 0 || display.UUID == "" {
				if len(displays) == 1 {
					m.DesktopSelectDisplay(p, displays[0])
				} else {
					m.DesktopPresentDisplays(p, displays)
				}
				return
			}
			p.Displays = append(p.Displays, display)
			m.DesktopSelectDisplay(p, display)
		}
	})
}

func (m *App) syncVirtualDisplaySize(p *MobileDesktopPage) {
	if p == nil || !p.Active || p.Floating || p.WindowOnly || !p.Display.Virtual || !p.VirtualDisplayAvailable {
		return
	}
	width, height := phoneDisplaySize(p.View)
	if width == 0 || height == 0 {
		return
	}
	curLandscape := p.Display.Width > p.Display.Height
	wantLandscape := width > height
	sameSize := (p.Display.Width == 2*width && p.Display.Height == 2*height) ||
		(p.Display.Width == width && p.Display.Height == height)
	if sameSize || (curLandscape == wantLandscape && p.Display.Width > 0 && p.Display.Height > 0) {
		return
	}
	p.wantVirtualW, p.wantVirtualH = width, height
	if p.virtualResizeBusy {
		return
	}
	p.virtualResizeBusy = true
	revision := p.targetRevision
	targetID, targetUUID := p.Display.ID, p.Display.UUID
	m.desktopDo(p, func(ctx context.Context) func() {
		resized, err := p.Client.CreateVirtualDisplay(ctx, width, height)
		return func() {
			p.virtualResizeBusy = false
			if revision != p.targetRevision || p.Display.ID != targetID || p.Display.UUID != targetUUID {
				return
			}
			if err == nil && resized.ID == targetID && resized.UUID == targetUUID {
				p.Display.Width, p.Display.Height = resized.Width, resized.Height
				for i := range p.Displays {
					if p.Displays[i].ID == targetID && p.Displays[i].UUID == targetUUID {
						p.Displays[i].Width, p.Displays[i].Height = resized.Width, resized.Height
					}
				}
				m.syncDesktopStreamOptions(p, true)
			}
			if (p.wantVirtualW != width || p.wantVirtualH != height) && p.wantVirtualW > 0 {
				m.syncVirtualDisplaySize(p)
			}
		}
	})
}

func (m *App) desktopDisplayList(p *MobileDesktopPage) {
	c := ui.Current()
	pal := m.Pal
	if p.appStatus != "" {
		ui.Text(p.appStatus).Style(s.FontSize(m.Font(14)), s.TextColor(pal.muted), s.LineHeight(1.5))
	}
	canCreate := p.canCreateVirtualDisplay()
	if len(p.Displays) == 0 && !p.Busy && !canCreate {
		ui.Text(tr("No displays available. Wake your Mac and refresh the list.")).Style(s.FontSize(m.Font(14)), s.TextColor(pal.muted))
		return
	}
	for i, display := range p.Displays {
		title := desktopDisplayTitle(display, i+1)
		button := m.phoneCard().Style(s.Width(s.Fill), s.Padding(14), s.Gap(12), s.Background(pal.surface), s.Radius(mobileRadiusGroup)).Label(title)
		button.Children(func() {
			icon := "device-desktop"
			if display.Virtual {
				icon = "device-mobile"
			}
			widgets.Icon(icon, 30, pal.link)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text(title).Style(s.FontSize(m.Font(16)), s.FontWeight(600), s.LineHeight(1.3))
				detail := fmt.Sprintf("%d × %d", display.Width, display.Height)
				if display.Main {
					detail += " · " + tr("Main display")
				}
				ui.Text(detail).Style(s.FontSize(m.Font(13)), s.FontFeatures("tnum"), s.TextColor(pal.muted))
			})
			widgets.Icon("chevron-right", 14, pal.muted)
		})
		button.OnClick(func() {
			defer m.Refresh()
			c.Blur()
			m.DesktopSelectDisplay(p, display)
		})
	}
	if canCreate {
		title := tr("Create a display for this phone")
		create := m.phoneCard().Key("desktop-create-virtual").Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(12, 14), s.Gap(12)).Label(title).Disabled(p.Busy)
		create.Children(func() {
			widgets.Icon("plus", 30, pal.link)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text(title).Style(s.FontSize(m.Font(16)), s.FontWeight(500), s.TextColor(widgets.LinkInk), s.LineHeight(1.3))
				ui.Text(tr("Experimental · Removed at session end")).Style(s.FontSize(m.Font(13)), s.TextColor(pal.muted), s.LineHeight(1.4))
			})
		})
		create.OnClick(func() {
			defer m.Refresh()
			c.Blur()
			m.desktopCreateVirtualDisplay(p)
		})
	}
	if p.VirtualDisplayAvailable {
		ui.Row().Key("desktop-auto-phone-display").Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(12, 14), s.Gap(12), s.Align(s.Center), s.Background(pal.surface), s.Radius(mobileRadiusGroup)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(tr("Auto-open phone display")).Style(s.FontSize(m.Font(15)), s.FontWeight(500), s.TextColor(pal.ink), s.LineHeight(1.3))
				ui.Text(tr("Fit resolution to this screen and rotate automatically")).Style(s.FontSize(m.Font(12)), s.TextColor(pal.muted), s.LineHeight(1.35))
			})
			m.PhoneSwitch(&p.PreferPhoneDisplay, tr("Auto-open phone display")).Disabled(p.Busy).OnChange(func() {
				path := m.desktopPrefsFile()
				pref := p.PreferPhoneDisplay
				go func() { _ = control.WritePreferPhoneDisplay(path, pref) }()
				m.Refresh()
			})
		})
	}
}
