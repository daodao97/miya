package mobile

import (
	"context"
	"fmt"
	"strings"
	"time"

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

func (m *App) desktopApplicationList(c *ui.Context, p *MobileDesktopPage) {
	pal := m.Pal
	ui.Row(c.Key("desktop-app-search-bar")).FillWidth().MinHeight(44).Padding(0, 4, 0, 12).Gap(8).AlignItems(ui.Center).Background(pal.surface).Radius(mobileRadiusControl).Children(func() {
		widgets.Icon(c, "search", 18, pal.muted)
		search := ui.TextInput(c.Key("desktop-app-search"), &p.AppSearch).Label(tr("Search apps")).Placeholder(tr("Search apps")).Grow(1).MinWidth(0).MinHeight(44).Padding(8, 0).FontSize(m.Font(16)).Background(pal.surface).Border(0, pal.surface).ReturnKey(ui.ReturnSearch).Disabled(p.Busy)
		if search.Submitted() {
			c.Blur()
		}
		if p.AppSearch != "" && !p.Busy {
			if m.navActionTinted(c, "clear-app-search", tr("Close search"), "x", 16, pal.muted).Clicked() {
				p.AppSearch = ""
			}
		}
	})
	if p.appStatus != "" {
		ui.Text(c, p.appStatus).FontSize(m.Font(14)).TextColor(pal.muted).LineHeight(1.5)
	}
	if p.Busy {
		ui.Spinner(c).Margin(12)
		return
	}
	var apps []desktop.Application
	query := strings.ToLower(strings.TrimSpace(p.AppSearch))
	for _, app := range p.Apps {
		if strings.Contains(strings.ToLower(app.Name+" "+app.BundleID+" "+app.ID), query) {
			apps = append(apps, app)
		}
	}
	if len(apps) == 0 && p.appStatus == "" {
		ui.Text(c, tr("No apps found.")).FontSize(m.Font(15)).TextColor(pal.muted)
	}
	for i := 0; i < len(apps); i += 3 {
		row := apps[i:min(i+3, len(apps))]
		ui.Row(c.Key(fmt.Sprintf("desktop-app-row-%d", i))).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
			for _, app := range row {
				button := m.phoneCard(c.Key("desktop-app-" + app.ID)).Column().Grow(1).Basis(0).MinWidth(0).Padding(8, 4).Gap(6).Radius(mobileRadiusGroup).Background(ui.Transparent).AlignItems(ui.Center).Label(fmt.Sprintf(tr("Open %s"), app.Name))
				if button.Pressed() {
					button.Background(pal.surface)
				}
				button.Children(func() {
					if image := p.appIcons[app.ID]; image != nil {
						ui.Image(c, image).Size(54, 54).Fit(ui.Contain)
					} else {
						ui.Box(c).Size(54, 54).Radius(13).Background(pal.surface).AlignItems(ui.Center).Justify(ui.Center).Children(func() { widgets.Icon(c, "apps", 28, pal.muted) })
					}
					ui.Text(c, app.Name).FontSize(m.Font(13)).MinHeight(m.Font(13) * 2.6).TextAlign(ui.Center).MaxLines(2).LineHeight(1.3)
				})
				if button.Clicked() {
					c.Blur()
					m.desktopLaunchApp(p, app)
				}
			}
			for n := len(row); n < 3; n++ {
				ui.Box(c).Grow(1).Basis(0).MinWidth(0)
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

func (m *App) desktopAppSwitcherPanel(c *ui.Context, p *MobileDesktopPage, left, bottom, width float32) {
	pal := m.Pal
	panel := ui.Column(c.Key("desktop-app-switcher")).Absolute().Left(left).Bottom(bottom).Width(width).Padding(12).Gap(10).
		Radius(mobileRadiusCard).Background(m.groupedSurface().Alpha(0.96)).Border(0.5, pal.sep).Shadow(0, 10, 28, 0, ui.RGBA(0, 0, 0, 0.28))
	if b := panel.Bounds(); b.H > 0 {
		p.overlays = append(p.overlays, ui.Rect{X: left, Y: p.View.H - bottom - b.H, W: width, H: b.H})
	}
	maxH := max(140, min(p.View.H-bottom-28, 420))
	panel.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("desktop-switcher-search-bar")).Grow(1).MinWidth(0).MinHeight(38).Padding(0, 4, 0, 10).Gap(6).AlignItems(ui.Center).Background(pal.surface).Radius(mobileRadiusControl).Children(func() {
				widgets.Icon(c, "search", 16, pal.muted)
				search := ui.TextInput(c.Key("desktop-switcher-search"), &p.AppSearch).Label(tr("Search apps")).Placeholder(tr("Search apps")).Grow(1).MinWidth(0).MinHeight(38).Padding(6, 0).FontSize(m.Font(14)).Background(pal.surface).Border(0, pal.surface).ReturnKey(ui.ReturnSearch)
				if search.Submitted() {
					c.Blur()
				}
				if p.AppSearch != "" {
					if m.navActionTinted(c, "clear-switcher-search", tr("Close search"), "x", 14, pal.muted).Clicked() {
						p.AppSearch = ""
					}
				}
			})
			refresh := m.phoneButton(c.Key("desktop-switcher-refresh")).Size(38, 38).Padding(0).Radius(19).Justify(ui.Center).AlignItems(ui.Center).Background(pal.surface).Label(tr("Refresh list")).Disabled(p.appSwitcherLoading)
			refresh.Children(func() { widgets.Icon(c, "refresh", 18, pal.ink) })
			if refresh.Clicked() {
				m.desktopRefreshAppSwitcher(p)
			}
		})
		ui.Scroll(c).FillWidth().MaxHeight(maxH - 64).Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				if p.runningErr != "" {
					ui.Text(c, p.runningErr).FontSize(m.Font(13)).TextColor(pal.muted).LineHeight(1.4)
				}
				if p.appSwitcherLoading && len(p.runningWindows) == 0 && len(p.Apps) == 0 {
					ui.Row(c).FillWidth().Justify(ui.Center).Padding(12).Children(func() { ui.Spinner(c) })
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
					ui.Text(c, tr("Running")).FontSize(m.Font(12)).FontWeight(600).TextColor(pal.muted)
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						for _, w := range running {
							key := desktopWindowKey(w)
							appName := textutil.FirstNonEmpty(w.App, w.Title, tr("Window"))
							subtitle := ""
							if w.Title != "" && w.Title != appName {
								subtitle = w.Title
							}
							row := m.phoneCard(c.Key("desktop-switch-win-" + key)).FillWidth().Padding(8, 10).Gap(10).AlignItems(ui.Center).Background(pal.surface).Radius(10).Label(fmt.Sprintf(tr("Switch to %s"), appName))
							row.Children(func() {
								var icon ui.ImageSource
								if app, ok := p.appForBundle(w.BundleID); ok {
									icon = p.appIcons[app.ID]
								}
								if icon != nil {
									ui.Image(c, icon).Size(28, 28).Fit(ui.Contain)
								} else {
									ui.Box(c).Size(28, 28).Radius(7).Background(pal.Bg).AlignItems(ui.Center).Justify(ui.Center).Children(func() { widgets.Icon(c, "apps", 16, pal.muted) })
								}
								ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, appName).FontSize(m.Font(14)).FontWeight(600).MaxLines(1)
									if subtitle != "" {
										ui.Text(c, subtitle).FontSize(m.Font(12)).TextColor(pal.muted).MaxLines(1)
									}
								})
								widgets.Icon(c, "chevron-right", 14, pal.muted)
							})
							if row.Clicked() {
								c.Blur()
								m.desktopSwitchToWindow(p, w)
							}
						}
					})
				}
				if p.AppsAvailable {
					var apps []desktop.Application
					for _, app := range p.Apps {
						if query == "" || strings.Contains(strings.ToLower(app.Name+" "+app.BundleID+" "+app.ID), query) {
							apps = append(apps, app)
						}
					}
					if len(apps) > 0 {
						ui.Text(c, tr("Apps")).FontSize(m.Font(12)).FontWeight(600).TextColor(pal.muted)
						for i := 0; i < len(apps); i += 3 {
							rowApps := apps[i:min(i+3, len(apps))]
							ui.Row(c.Key(fmt.Sprintf("desktop-switcher-app-row-%d", i))).FillWidth().Gap(6).AlignItems(ui.Start).Children(func() {
								for _, app := range rowApps {
									btn := m.phoneCard(c.Key("desktop-switcher-app-" + app.ID)).Column().Grow(1).Basis(0).MinWidth(0).Padding(6, 4).Gap(4).Radius(10).Background(ui.Transparent).AlignItems(ui.Center).Label(fmt.Sprintf(tr("Open %s"), app.Name))
									if btn.Pressed() {
										btn.Background(pal.surface)
									}
									btn.Children(func() {
										if icon := p.appIcons[app.ID]; icon != nil {
											ui.Image(c, icon).Size(44, 44).Fit(ui.Contain)
										} else {
											ui.Box(c).Size(44, 44).Radius(10).Background(pal.surface).AlignItems(ui.Center).Justify(ui.Center).Children(func() { widgets.Icon(c, "apps", 22, pal.muted) })
										}
										ui.Text(c, app.Name).FontSize(m.Font(12)).MinHeight(m.Font(12) * 2.5).TextAlign(ui.Center).MaxLines(2).LineHeight(1.25)
									})
									if btn.Clicked() {
										c.Blur()
										m.desktopLaunchAppInFullDesktop(p, app)
									}
								}
								for n := len(rowApps); n < 3; n++ {
									ui.Box(c).Grow(1).Basis(0).MinWidth(0)
								}
							})
						}
					}
				}
				if len(running) == 0 && len(p.Apps) == 0 && !p.appSwitcherLoading && p.runningErr == "" {
					ui.Text(c, tr("No apps found.")).FontSize(m.Font(14)).TextColor(pal.muted)
				}
			})
		})
	})
}
