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
	uiruntime.Invalidate()
}

// windowBackground fills a new window until its first frame paints.
func windowBackground(app *App) string {
	if app.wantsDark() {
		return "#1a1a1c"
	}
	return "#ffffff"
}

// appearanceSettings chooses light, dark or the system's appearance.
func (app *App) appearanceSettings(c *ui.Context) {
	title := tr("Appearance")
	widgets.SettingRow(c, title, "", func() {
		opts := []widgets.Option[string]{
			{Value: "", Label: tr("System")},
			{Value: "light", Label: tr("Light")},
			{Value: "dark", Label: tr("Dark")},
		}
		if next, changed := widgets.SegmentedOption(c.Key("appearance"), app.Appearance, opts, func(el ui.Element) { el.Label(title) }); changed {
			app.setAppearance(next)
		}
	})
}

func (app *App) projectIconSettings(c *ui.Context) {
	if show, changed := widgets.SettingSwitch(c.Key("project-icons-setting"), "project-icons", tr("Show project icons"), "", app.projectIconsShown(), false); changed {
		app.setProjectIconsShown(show)
	}
}
