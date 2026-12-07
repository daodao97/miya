package desktopui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"miya/internal/widgets"
)

func (app *App) agentEnvironmentSettings() {

	env := app.C.AgentEnvironment()
	if env.Platform != "windows" {
		return
	}
	widgets.SettingsGroup(tr("Agent environment"), tr("Agents are installed and run in the selected environment. Windows and WSL keep separate sign-ins."), func() {
		on := env.WSL != ""
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Switch(widgets.ValueSignal(&on), "").Key("wsl").Label(tr("Run agents in WSL")).Disabled(env.Busy).OnChange(func() {
			next := ""
			if on {
				next = "*"
			}
			app.C.SetAgentEnvironment(next)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if on {
			value := env.WSL
			if value == "*" {
				value = ""
			}
			if draft, ok := app.settingDrafts["agentWSL"]; ok {
				value = draft
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
				field := ui.TextInput(widgets.ValueSignal(&value)).Placeholder(tr("Default distribution")).Key("distribution").Label(tr("WSL distribution")).Style(s.Grow(1)).Disabled(env.Busy)
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				field.OnChange(func() {
					app.settingDrafts["agentWSL"] = value
				})
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				widgets.SmallButton(tr("Save"), env.Busy).Key("save").OnClick(func() {
					defer app.Bump()
					next := value
					if next == "" {
						next = "*"
					}
					app.C.SetAgentEnvironment(next)
					delete(app.settingDrafts, "agentWSL")
				})
			})
			ui.Text(tr("Use a distribution already installed in WSL, such as Ubuntu.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if env.Busy {
			ui.Text(tr("Finish running tasks before changing the agent environment.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
		}
	})
}
