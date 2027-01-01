package desktopui

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/prefs"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

func (app *App) wantsDark() bool {
	switch app.Appearance {
	case "dark":
		return true
	case "light":
		return false
	}
	return widgets.SystemDark.Load()
}

// applyAppearance switches the palette when the wanted appearance or message
// font size changes.
func (app *App) ApplyAppearance() {
	dark := app.wantsDark()
	fontSize := widgets.DesktopMessageFontSize()
	if !app.themed || dark != app.Dark || fontSize != app.appliedFontSize {
		app.Theme = widgets.ApplyDesktopPalette(dark)
		app.Md.Theme = widgets.DesktopMarkdownThemeFor(fontSize)
		app.Dark, app.themed, app.appliedFontSize = dark, true, fontSize
	}
}

func (app *App) setAppearance(v string) {
	v = prefs.NormalizeAppearance(v)
	app.Appearance = v
	prefs.Save("appearance", v)
	if uiruntime.CurrentWindow() != nil {
		mygo.Theme.SetSource(widgets.ThemeSource(v))
		widgets.SystemDark.Store(mygo.Theme.IsDark())
	}
	if app.WorkspaceHub != nil {
		for _, other := range app.WorkspaceHub.Sessions {
			if other != nil && other != app {
				other.Appearance = v
				other.Bump()
			}
		}
	}
	app.Bump()
	uiruntime.Invalidate()
}

func (app *App) setMessageFontSize(size float32) {
	widgets.SetDesktopMessageFontSize(size)
	app.ApplyAppearance()
	if app.WorkspaceHub != nil {
		for _, other := range app.WorkspaceHub.Sessions {
			if other != nil && other != app {
				other.ApplyAppearance()
				other.Bump()
			}
		}
	}
	app.Bump()
	uiruntime.Invalidate()
}

// watchAppearance applies the workspace theme to ctx and keeps it in sync
// with Appearance, system dark mode, and message font size changes.
func (app *App) watchAppearance(ctx *ui.Context) {
	app.ensureSignals()
	app.ApplyAppearance()
	ctx.SetTheme(app.Theme)
	ui.Watch(func() [2]int {
		app.revSignal().Get()
		widgets.SystemDarkSignal.Get()
		dark := 0
		if app.wantsDark() {
			dark = 1
		}
		return [2]int{dark, int(widgets.DesktopMessageFontSize() + 0.5)}
	}, func(_, _ [2]int) {
		app.ApplyAppearance()
		ctx.SetTheme(app.Theme)
	})
}

// In automatic mode a companion window must follow changes while it is open.
// A fixed SetTheme would pin the appearance from the first frame.
func (app *App) bindWindowTheme(c *ui.Context) {
	light, dark := widgets.DesktopTheme(false), widgets.DesktopTheme(true)
	apply := func(appearance string) {
		switch appearance {
		case "light":
			c.SetTheme(light)
		case "dark":
			c.SetTheme(dark)
		default:
			c.SetThemes(light, dark)
		}
	}
	apply(app.Appearance)
	ui.Watch(func() string {
		app.revSignal().Get()
		return app.Appearance
	}, func(next, _ string) { apply(next) })
}

// windowBackground fills a new window until its first frame paints.
func windowBackground(app *App) string {
	if app.wantsDark() {
		return "#1a1a1c"
	}
	return "#ffffff"
}

// appearanceSettings chooses light, dark or the system's appearance.
func (app *App) appearanceSettings() {

	title := tr("Appearance")
	widgets.SettingRow(title, "", func() {
		opts := []widgets.Option[string]{
			{Value: "", Label: tr("System")},
			{Value: "light", Label: tr("Light")},
			{Value: "dark", Label: tr("Dark")},
		}
		widgets.SegmentedOption("appearance", app.Appearance, opts, func(el ui.Element) { el.Label(title) }, func(next string) {
			app.setAppearance(next)
		})
	})
}

func (app *App) messageFontSizeSettings() {
	title := tr("Message font size")
	help := tr("Applies to desktop conversations and the composer.")
	current := widgets.DesktopMessageFontSize()
	widgets.SettingRow(title, help, func() {
		opts := make([]widgets.Option[float32], len(widgets.DesktopMessageFontSizes))
		for i, sz := range widgets.DesktopMessageFontSizes {
			opts[i] = widgets.Option[float32]{Value: sz, Label: fmt.Sprintf("%.0fpx", sz)}
		}
		widgets.SegmentedOption("message-font-size", current, opts, func(el ui.Element) { el.Label(title) }, func(next float32) {
			app.setMessageFontSize(next)
		})
	})
}

func (app *App) projectIconSettings() {

	widgets.SettingSwitch("project-icons", tr("Show project icons"), "", app.projectIconsShown(), false, func(show bool) {
		app.setProjectIconsShown(show)
	})
}
