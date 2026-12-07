package desktopui

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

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

// applyAppearance switches the palette when the wanted appearance changes.
func (app *App) ApplyAppearance() {
	if dark := app.wantsDark(); !app.themed || dark != app.Dark {
		app.Theme = widgets.ApplyDesktopPalette(dark)
		app.Md.Theme = &markdown.Theme{Link: widgets.LinkInk}
		app.Dark, app.themed = dark, true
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
	app.Bump()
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
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		widgets.SegmentedOption("appearance", app.Appearance, opts, func(el ui.Element) { el.Label(title) }, func(next string) {
			app.setAppearance(next)
		})
	})
}

func (app *App) projectIconSettings() {

	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	widgets.SettingSwitch("project-icons", tr("Show project icons"), "", app.projectIconsShown(), false, func(show bool) {
		app.setProjectIconsShown(show)
	})
}
