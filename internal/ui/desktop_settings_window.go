package desktopui

import (
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// settingsWindowOpener opens Settings in a window of its own. The desktop
// app installs it; without it (tests, no window system) Settings shows in
// place of the chat.
var settingsWindowOpener func(*App)

// settingsWindow is the open Settings window, nil when closed.
var settingsWindow *mygo.Window

// openSettings shows Settings, on tab when tab is not negative. It reports
// whether Settings opened in its own window.
func (app *App) openSettings(tab int) bool {
	defer app.Bump()
	app.closeMenus()
	app.account.invalidateLoginsOnReturn()
	if tab >= 0 {
		app.SettingsTab = tab
	}
	app.prepareSettingsTab()
	if settingsWindowOpener != nil && !app.Mobile {
		if app.Section == "Settings" {
			app.Section = ""
		}
		hub := app.EnsureDesktopWorkspaces()
		hub.settingsSource = nil
		if hub.windowShowing(app) != nil {
			hub.settingsSource = app
		}
		if hub.settingsTarget != nil {
			hub.settingsTarget.Set(hub.settingsWorkspace())
		}
		settingsWindowOpener(app)
		return true
	}
	app.Section = "Settings"
	return false
}

// showSettingsWindow opens the Settings window, or brings it forward.
func (app *App) showSettingsWindow() {
	if w := settingsWindow; w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
		w.Invalidate()
		mygo.App.Focus()
		return
	}
	hub := app.EnsureDesktopWorkspaces()
	opts := mygo.WindowOptions{
		Title:                tr("Settings"),
		Width:                780,
		Height:               700,
		MinWidth:             560,
		MinHeight:            420,
		TitleBarStyle:        mygo.TitleBarHidden,
		TitleBarHeight:       platformTitleBarHeight(),
		TrafficLightPosition: &mygo.Point{X: 18, Y: 20},
		BackgroundColor:      windowBackground(hub.settingsWorkspace()),
		StateKey:             "settings",
		Content:              ui.View(hub.settingsWindowView),
	}
	if runtime.GOOS == "darwin" {
		opts.Vibrancy = mygo.VibrancyWindow
	}
	w := mygo.NewWindow(opts)
	settingsWindow = w
	remove := uiruntime.AddCompanionWindow(w)
	w.OnFocus(func() {
		w.Update(func() {
			source := hub.settingsWorkspace()
			source.account.invalidateLoginsOnReturn()
			if source.SettingsTab == AgentsSettingsTab || source.SettingsTab == AccountSettingsTab {
				source.Bump()
			} else if source.SettingsTab == remoteControlSettingsTab {
				source.refreshRemotePermissions()
				source.Bump()
			} else if source.SettingsTab == ExtensionsSettingsTab {
				source.extensions.invalidate()
				source.Bump()
			} else if source.SettingsTab == AdvancedSettingsTab && runtime.GOOS == "darwin" {
				source.refreshChromeProfiles()
				source.Bump()
			} else if source.SettingsTab == UsageSettingsTab {
				source.ensureUsageStatsLoaded(false)
				source.Bump()
			}
		})
	})
	w.OnClosed(func() {
		remove()
		if settingsWindow == w {
			settingsWindow = nil
			hub.settingsSource = nil
		}
	})
	w.Focus()
	mygo.App.Focus()
}

func (m *DesktopWorkspaces) settingsWorkspace() *App {
	if m.settingsSource != nil {
		return m.settingsSource
	}
	return m.Active
}

// settingsWindowView shows which workspace the settings apply to.
func (m *DesktopWorkspaces) settingsWindowView() {
	if m.settingsTarget == nil {
		m.settingsTarget = ui.NewSignal(m.settingsWorkspace())
	}
	ui.DynamicOn(m.settingsTarget.Get, m.renderSettingsWindow)
}

func (m *DesktopWorkspaces) renderSettingsWindow(app *App) {
	ctx := ui.Current()
	id := m.idOf(app)
	widgets.UseInterfaceLanguage()
	app.watchAppearance(ctx)
	surfaceBg := func() s.Color {
		if ctx.Vibrancy().Get() && !ctx.Preferences().ReduceTransparency {
			return s.Transparent
		}
		return widgets.Canvas
	}
	ctx.Root().Style(s.Background(surfaceBg))

	bar := ctx.TitleBar()
	ui.Column().Key("workspace:"+id).Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(surfaceBg), s.TextColor(widgets.Ink), s.FontSize(13)).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(func() float32 { return titleBarHeight(bar.Get()) }),
			s.NoShrink(true),
			s.PaddingX(func() float32 {
				b := bar.Get()
				return max(88, max(b.Left, b.Right)+paneToggleInset)
			}),
			s.Align(s.Center),
			s.Justify(s.Center),
		).DragWindow().Children(func() {
			ui.Text(tr("Settings")+" · "+m.workspaceTitle(id)).Style(s.MinWidth(0), s.FontSize(widgets.TypeTitle), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
		})
		app.settingsView()
	})
	app.profileDialogView()
	app.providerDialogView()
	// What Settings changes (appearance, language, agents…) shows in the
	// main window too. The main window never redraws this one from its own
	// frames, so the two cannot keep each other drawing.
	if w := mainWindow(); w != nil && !w.IsDestroyed() {
		w.Invalidate()
	}
}
