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
		on := ui.NewSignal(env.WSL != "")
		ui.Switch(on, "").Key("wsl").Label(tr("Run agents in WSL")).Disabled(env.Busy).OnChange(func() {
			defer app.Bump()
			next := ""
			if on.Peek() {
				next = "*"
			}
			app.C.SetAgentEnvironment(next)
		})
		if on.Peek() {
			value := env.WSL
			if value == "*" {
				value = ""
			}
			if draft, ok := app.settingDrafts["agentWSL"]; ok {
				value = draft
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				valSig := widgets.ValueSignal(&value)
				field := ui.TextInput(valSig).Placeholder(tr("Default distribution")).Key("distribution").Label(tr("WSL distribution")).Style(s.Grow(1)).Disabled(env.Busy)
				field.OnChange(func() {
					app.settingDrafts["agentWSL"] = valSig.Peek()
				})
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
		if env.Busy {
			ui.Text(tr("Finish running tasks before changing the agent environment.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
		}
	})
}
