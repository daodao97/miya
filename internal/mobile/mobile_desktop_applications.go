package mobile

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (m *App) DesktopChooseApps(p *MobileDesktopPage) {
	if !p.Pickable || !p.AppsAvailable || p.Busy {
		return
	}
	p.InvalidateTarget()
	p.PickerTab, p.appStatus = 1, ""
	m.DesktopStage(p, "picker", tr("Apps"), "", true)
	m.desktopDo(p, func(ctx context.Context) func() {
		apps, err := p.Client.Applications(ctx)
		icons := map[string]ui.ImageSource{}
		if err == nil {
			for i := range apps {
				if len(apps[i].Icon) > 0 {
					icons[apps[i].ID], _ = ui.DecodeImage(apps[i].Icon)
				}
				apps[i].Icon = nil
			}
		}
		return func() {
			p.Busy = false
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			if err != nil {
				p.appStatus = tr("Unable to load apps") + ": " + err.Error()
				return
			}
			p.Apps, p.appIcons = apps, icons
		}
	})
}

// LaunchedDesktopWindow picks the best matching window for app using bundle
// identity (ordered front-to-back as returned by macOS): newly created windows
// take precedence, otherwise the frontmost existing window of the app is chosen
// immediately so already-open apps open without waiting or dumping to the picker.
func LaunchedDesktopWindow(app desktop.Application, before, after []desktop.Window) (desktop.Window, bool) {
	if app.BundleID == "" {
		return desktop.Window{}, false
	}
	known := map[string]bool{}
	for _, w := range before {
		known[desktopWindowKey(w)] = true
	}
	var matches, fresh []desktop.Window
	for _, w := range after {
		if w.BundleID != app.BundleID {
			continue
		}
		matches = append(matches, w)
		if !known[desktopWindowKey(w)] {
			fresh = append(fresh, w)
		}
	}
	if len(fresh) > 0 {
		return fresh[0], true
	}
	if len(matches) > 0 {
		return matches[0], true
	}
	return desktop.Window{}, false
}

func (m *App) desktopLaunchApp(p *MobileDesktopPage, app desktop.Application) {
	if !p.Pickable || !p.AppsAvailable || p.Busy {
		return
	}
	p.InvalidateTarget()
	m.DesktopStage(p, "connecting", fmt.Sprintf(tr("Opening %s…"), app.Name), tr("Waiting for the app window on your Mac."), true)
	m.desktopDo(p, func(ctx context.Context) func() {
		// A frame requested before opening the launcher may still occupy the
		// capture path. Wait for it before taking the pre-launch snapshot.
		before, err := desktopAppWindows(ctx, p.Client)
		if err == nil {
			// If the app already has an open window, bring its frontmost window
			// up and switch straight into it without running open -a or polling.
			if existing, ok := LaunchedDesktopWindow(app, nil, before); ok {
				focusErr := p.Client.FocusWindow(ctx, existing)
				switch {
				case focusErr == nil:
					return func() { m.desktopSelect(p, existing) }
				case control.Status(focusErr) == 410:
					return func() { m.DesktopFinish(p, focusErr.Error()) }
				case control.Status(focusErr) == 423:
					err = focusErr
				}
			}
		}
		var opened desktop.Application
		if err == nil {
			opened, err = p.Client.LaunchApplication(ctx, app.ID)
		}
		if err != nil {
			return func() {
				if control.Status(err) == 410 {
					m.DesktopFinish(p, err.Error())
					return
				}
				m.DesktopStage(p, "picker", tr("Apps"), "", false)
				p.appStatus = tr("Unable to open app") + ": " + err.Error()
				if control.Status(err) == 423 {
					// Enter the live screen so the Unlock Mac flow (and Face ID
					// auto-unlock) starts immediately, then resume opening the app.
					pending := app
					if p.DisplaysAvailable && len(p.Displays) > 0 {
						m.DesktopSelectDisplay(p, p.Displays[0])
						p.pendingLaunchApp = &pending
					} else if !p.DisplaysAvailable {
						m.desktopSelectFull(p)
						p.pendingLaunchApp = &pending
					}
				}
			}
		}
		var windows []desktop.Window
		first := true
		for deadline := time.Now().Add(9 * time.Second); time.Now().Before(deadline); {
			if !first {
				if !control.Wait(ctx, 250*time.Millisecond) {
					return func() {}
				}
			} else {
				first = false
				// Only skip the initial pause when the app already had a window.
				if _, ok := LaunchedDesktopWindow(opened, nil, before); !ok {
					if !control.Wait(ctx, 300*time.Millisecond) {
						return func() {}
					}
				}
			}
			windows, err = p.Client.Windows(ctx)
			if control.Status(err) == 429 {
				continue
			}
			if err != nil {
				break
			}
			if w, ok := LaunchedDesktopWindow(opened, before, windows); ok {
				return func() { m.desktopSelect(p, w) }
			}
		}
		return func() {
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			p.Windows, p.Thumbs, p.PickerTab = windows, nil, 0
			m.DesktopStage(p, "picker", tr("Select a window to control"), "", false)
			p.appStatus = tr("App opened. Select its window below, or view the full desktop.")
			if err != nil {
				p.appStatus = err.Error()
			}
			m.desktopLoadThumbs(p)
		}
	})
}

func desktopAppWindows(ctx context.Context, client *control.Client) ([]desktop.Window, error) {
	deadline := time.Now().Add(6 * time.Second)
	for {
		windows, err := client.Windows(ctx)
		if control.Status(err) != 429 || !time.Now().Before(deadline) {
			return windows, err
		}
		if !control.Wait(ctx, 250*time.Millisecond) {
			return nil, ctx.Err()
		}
	}
}

func (m *App) desktopApplicationList(p *MobileDesktopPage) {
	c := ui.Current()
	pal := m.Pal
	// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("desktop-app-search-bar").Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(0, 4, 0, 12), s.Gap(8), s.Align(s.Center), s.Background(pal.surface), s.Radius(mobileRadiusControl)).Children(func() {
		widgets.Icon("search", 18, pal.muted)
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.AppSearch in a *ui.Signal and pass it
		// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
		search := ui.TextInput(&p.AppSearch).Placeholder(tr("Search apps")).ReturnKey(ui.ReturnSearch).Key("desktop-app-search").Label(tr("Search apps")).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Padding(8, 0), s.FontSize(m.Font(16)), s.Background(pal.surface), s.BorderWidth(0), s.BorderColor(pal.surface)).Disabled(p.Busy)
		search.OnSubmit(func() {
			c.Blur()
		})
		if p.AppSearch != "" && !p.Busy {
			// TODO(mygo 1.0): this handler changes p.AppSearch, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			m.navActionTinted("clear-app-search", tr("Close search"), "x", 16, pal.muted).OnClick(func() {
				p.AppSearch = ""
			})
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p.appStatus != "" {
		// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(p.appStatus).Style(s.FontSize(m.Font(14)), s.TextColor(pal.muted), s.LineHeight(1.5))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p.Busy {
		ui.Spinner().Style(s.Margin(12))
		return
	}
	var apps []desktop.Application
	query := strings.ToLower(strings.TrimSpace(p.AppSearch))
	for _, app := range p.Apps {
		if strings.Contains(strings.ToLower(app.Name+" "+app.BundleID+" "+app.ID), query) {
			apps = append(apps, app)
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(apps) == 0 && p.appStatus == "" {
		// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(tr("No apps found.")).Style(s.FontSize(m.Font(15)), s.TextColor(pal.muted))
	}
	for i := 0; i < len(apps); i += 3 {
		row := apps[i:min(i+3, len(apps))]
		ui.Row().Key(fmt.Sprintf("desktop-app-row-%d", i)).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
			for _, app := range row {
				// TODO(mygo 1.0): phoneCard no longer takes a context: give the key to the element it makes with .Key
				button := m.phoneCard().Style(s.Direction(s.Vertical), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(8, 4), s.Gap(6), s.Radius(mobileRadiusGroup), s.Background(s.Transparent), s.Align(s.Center)).Label(fmt.Sprintf(tr("Open %s"), app.Name))
				// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
				if button.Pressed() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					button.Background(pal.surface)
				}
				button.Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if image := p.appIcons[app.ID]; image != nil {
						ui.Image(image).Fit(ui.Contain).Style(s.Width(54), s.Height(54))
					} else {
						// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(s.Width(54), s.Height(54), s.Radius(13), s.Background(pal.surface), s.Align(s.Center), s.Justify(s.Center)).Children(func() { widgets.Icon("apps", 28, pal.muted) })
					}
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .MinHeight(m.Font(13) * 2.6) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(app.Name).Style(s.FontSize(m.Font(13)), s.MinHeight(m.Font(13)*2.6), s.TextAlign(s.Center), s.MaxLines(2), s.LineHeight(1.3))
				})
				button.OnClick(func() {
					c.Blur()
					m.desktopLaunchApp(p, app)
				})
			}
			for n := len(row); n < 3; n++ {
				ui.Box().Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
			}
		})
	}
}

// DesktopToggleAppSwitcher opens or closes the in-place app switcher over the
// live full desktop without interrupting the stream or leaving full-desktop mode.
func (m *App) DesktopToggleAppSwitcher(p *MobileDesktopPage) {
	if !p.Pickable || !p.AppsAvailable {
		return
	}
	if p.appSwitcher {
		p.appSwitcher = false
		return
	}
	p.appSwitcher, p.More, p.keyboard = true, false, false
	m.desktopRefreshAppSwitcher(p)
}

func (m *App) desktopRefreshAppSwitcher(p *MobileDesktopPage) {
	if p.appSwitcherLoading {
		return
	}
	p.appSwitcherLoading, p.runningErr = true, ""
	needApps := p.AppsAvailable && len(p.Apps) == 0
	m.desktopDo(p, func(ctx context.Context) func() {
		windows, winErr := desktopAppWindows(ctx, p.Client)
		var apps []desktop.Application
		var icons map[string]ui.ImageSource
		var appErr error
		if needApps {
			apps, appErr = p.Client.Applications(ctx)
			if appErr == nil {
				icons = map[string]ui.ImageSource{}
				for i := range apps {
					if len(apps[i].Icon) > 0 {
						icons[apps[i].ID], _ = ui.DecodeImage(apps[i].Icon)
					}
					apps[i].Icon = nil
				}
			}
		}
		return func() {
			p.appSwitcherLoading = false
			if control.Status(winErr) == 410 || control.Status(appErr) == 410 {
				m.DesktopFinish(p, textutil.FirstNonEmpty(errString(winErr), errString(appErr)))
				return
			}
			if winErr == nil {
				p.runningWindows = windows
			} else if !needApps || appErr != nil {
				p.runningErr = winErr.Error()
			}
			if needApps && appErr == nil {
				p.Apps, p.appIcons = apps, icons
			} else if needApps && appErr != nil && p.runningErr == "" {
				p.runningErr = appErr.Error()
			}
		}
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (p *MobileDesktopPage) appForBundle(bundleID string) (desktop.Application, bool) {
	if bundleID == "" {
		return desktop.Application{}, false
	}
	for _, app := range p.Apps {
		if app.BundleID == bundleID {
			return app, true
		}
	}
	return desktop.Application{}, false
}

func (m *App) desktopSwitchToWindow(p *MobileDesktopPage, w desktop.Window) {
	p.appSwitcher = false
	p.Status = fmt.Sprintf(tr("Switching to %s…"), textutil.FirstNonEmpty(w.App, w.Title))
	m.desktopDo(p, func(ctx context.Context) func() {
		err := p.Client.FocusWindow(ctx, w)
		return func() {
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			if err != nil {
				p.Status = err.Error()
				return
			}
			p.Status = p.ConnectedStatus()
		}
	})
}

func (m *App) desktopLaunchAppInFullDesktop(p *MobileDesktopPage, app desktop.Application) {
	p.appSwitcher = false
	p.Status = fmt.Sprintf(tr("Opening %s…"), app.Name)
	m.desktopDo(p, func(ctx context.Context) func() {
		_, err := launchDesktopAppWithRetry(ctx, p.Client, app.ID)
		return func() {
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			if control.Status(err) == 423 {
				m.DesktopLockChanged(p, true)
				return
			}
			if err != nil {
				p.Status = tr("Unable to open app") + ": " + err.Error()
				return
			}
			p.Status = p.ConnectedStatus()
		}
	})
}

func launchDesktopAppWithRetry(ctx context.Context, client *control.Client, id string) (desktop.Application, error) {
	deadline := time.Now().Add(4 * time.Second)
	for {
		opened, err := client.LaunchApplication(ctx, id)
		if control.Status(err) != 429 || !time.Now().Before(deadline) {
			return opened, err
		}
		if !control.Wait(ctx, 120*time.Millisecond) {
			return desktop.Application{}, ctx.Err()
		}
	}
}

func (m *App) desktopAppSwitcherPanel(p *MobileDesktopPage, left, bottom, width float32) {
	c := ui.Current()
	pal := m.Pal
	// TODO(mygo 1.0): .Background(m.groupedSurface().Alpha(0.96)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(pal.sep) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
	panel := ui.Column().Key("desktop-app-switcher").Style(s.Position(s.Absolute), s.Left(left), s.Bottom(bottom), s.Width(width), s.Padding(12), s.Gap(10), s.Radius(mobileRadiusCard), s.Background(m.groupedSurface().Alpha(0.96)), s.BorderWidth(0.5), s.BorderColor(pal.sep), s.Shadow(s.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: 0, Color: s.RGBA(0, 0, 0, 0.28)}))
	if b := panel.Bounds(); b.H > 0 {
		p.overlays = append(p.overlays, ui.Rect{X: left, Y: p.View.H - bottom - b.H, W: width, H: b.H})
	}
	maxH := max(140, min(p.View.H-bottom-28, 420))
	panel.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key("desktop-switcher-search-bar").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(38), s.Padding(0, 4, 0, 10), s.Gap(6), s.Align(s.Center), s.Background(pal.surface), s.Radius(mobileRadiusControl)).Children(func() {
				widgets.Icon("search", 16, pal.muted)
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.AppSearch in a *ui.Signal and pass it
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
				search := ui.TextInput(&p.AppSearch).Placeholder(tr("Search apps")).ReturnKey(ui.ReturnSearch).Key("desktop-switcher-search").Label(tr("Search apps")).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(38), s.Padding(6, 0), s.FontSize(m.Font(14)), s.Background(pal.surface), s.BorderWidth(0), s.BorderColor(pal.surface))
				search.OnSubmit(func() {
					c.Blur()
				})
				if p.AppSearch != "" {
					// TODO(mygo 1.0): this handler changes p.AppSearch, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					m.navActionTinted("clear-switcher-search", tr("Close search"), "x", 14, pal.muted).OnClick(func() {
						p.AppSearch = ""
					})
				}
			})
			// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			refresh := m.phoneButton().Style(s.Width(38), s.Height(38), s.Padding(0), s.Radius(19), s.Justify(s.Center), s.Align(s.Center), s.Background(pal.surface)).Label(tr("Refresh list")).Disabled(p.appSwitcherLoading)
			refresh.Children(func() { widgets.Icon("refresh", 18, pal.ink) })
			refresh.OnClick(func() {
				m.desktopRefreshAppSwitcher(p)
			})
		})
		// TODO(mygo 1.0): .MaxHeight(maxH - 64) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(maxH-64)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if p.runningErr != "" {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(p.runningErr).Style(s.FontSize(m.Font(13)), s.TextColor(pal.muted), s.LineHeight(1.4))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if p.appSwitcherLoading && len(p.runningWindows) == 0 && len(p.Apps) == 0 {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(12)).Children(func() { ui.Spinner() })
					return
				}
				query := strings.ToLower(strings.TrimSpace(p.AppSearch))
				var running []desktop.Window
				for _, w := range p.runningWindows {
					if query == "" || strings.Contains(strings.ToLower(w.App+" "+w.Title+" "+w.BundleID), query) {
						running = append(running, w)
					}
				}
				if len(running) > 0 {
					// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Running")).Style(s.FontSize(m.Font(12)), s.FontWeight(600), s.TextColor(pal.muted))
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						for _, w := range running {
							key := desktopWindowKey(w)
							appName := textutil.FirstNonEmpty(w.App, w.Title, tr("Window"))
							subtitle := ""
							if w.Title != "" && w.Title != appName {
								subtitle = w.Title
							}
							// TODO(mygo 1.0): phoneCard no longer takes a context: give the key to the element it makes with .Key
							// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							row := m.phoneCard().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(10), s.Align(s.Center), s.Background(pal.surface), s.Radius(10)).Label(fmt.Sprintf(tr("Switch to %s"), appName))
							row.Children(func() {
								var icon ui.ImageSource
								if app, ok := p.appForBundle(w.BundleID); ok {
									icon = p.appIcons[app.ID]
								}
								if icon != nil {
									ui.Image(icon).Fit(ui.Contain).Style(s.Width(28), s.Height(28))
								} else {
									// TODO(mygo 1.0): .Background(pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Box().Style(s.Width(28), s.Height(28), s.Radius(7), s.Background(pal.Bg), s.Align(s.Center), s.Justify(s.Center)).Children(func() { widgets.Icon("apps", 16, pal.muted) })
								}
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(appName).Style(s.FontSize(m.Font(14)), s.FontWeight(600), s.MaxLines(1))
									if subtitle != "" {
										// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(subtitle).Style(s.FontSize(m.Font(12)), s.TextColor(pal.muted), s.MaxLines(1))
									}
								})
								widgets.Icon("chevron-right", 14, pal.muted)
							})
							row.OnClick(func() {
								c.Blur()
								m.desktopSwitchToWindow(p, w)
							})
						}
					})
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if p.AppsAvailable {
					var apps []desktop.Application
					for _, app := range p.Apps {
						if query == "" || strings.Contains(strings.ToLower(app.Name+" "+app.BundleID+" "+app.ID), query) {
							apps = append(apps, app)
						}
					}
					if len(apps) > 0 {
						// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Apps")).Style(s.FontSize(m.Font(12)), s.FontWeight(600), s.TextColor(pal.muted))
						for i := 0; i < len(apps); i += 3 {
							rowApps := apps[i:min(i+3, len(apps))]
							ui.Row().Key(fmt.Sprintf("desktop-switcher-app-row-%d", i)).Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Start)).Children(func() {
								for _, app := range rowApps {
									// TODO(mygo 1.0): phoneCard no longer takes a context: give the key to the element it makes with .Key
									btn := m.phoneCard().Style(s.Direction(s.Vertical), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(6, 4), s.Gap(4), s.Radius(10), s.Background(s.Transparent), s.Align(s.Center)).Label(fmt.Sprintf(tr("Open %s"), app.Name))
									// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
									if btn.Pressed() {
										// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
										btn.Background(pal.surface)
									}
									btn.Children(func() {
										if icon := p.appIcons[app.ID]; icon != nil {
											ui.Image(icon).Fit(ui.Contain).Style(s.Width(44), s.Height(44))
										} else {
											// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
											ui.Box().Style(s.Width(44), s.Height(44), s.Radius(10), s.Background(pal.surface), s.Align(s.Center), s.Justify(s.Center)).Children(func() { widgets.Icon("apps", 22, pal.muted) })
										}
										// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										// TODO(mygo 1.0): .MinHeight(m.Font(12) * 2.5) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(app.Name).Style(s.FontSize(m.Font(12)), s.MinHeight(m.Font(12)*2.5), s.TextAlign(s.Center), s.MaxLines(2), s.LineHeight(1.25))
									})
									btn.OnClick(func() {
										c.Blur()
										m.desktopLaunchAppInFullDesktop(p, app)
									})
								}
								for n := len(rowApps); n < 3; n++ {
									ui.Box().Style(s.Grow(1), s.Basis(0), s.MinWidth(0))
								}
							})
						}
					}
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(running) == 0 && len(p.Apps) == 0 && !p.appSwitcherLoading && p.runningErr == "" {
					// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("No apps found.")).Style(s.FontSize(m.Font(14)), s.TextColor(pal.muted))
				}
			})
		})
	})
}
