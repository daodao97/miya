package desktopui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"miya/internal/agent/cliupdate"
	"miya/internal/widgets"
)

func (app *App) agentUpdateStatus(info cliupdate.Info) {
	if info.Version != "" {
		label := info.Version
		if info.Previous != "" && info.Previous != info.Version {
			label = info.Previous + " → " + info.Version
		}
		ui.Text(label).Style(s.FontSize(11), s.TextColor(widgets.Muted))
	}
	switch {
	case info.Checking:
		ui.Text(tr("Checking for updates…")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
	case info.Error != "":
		ui.Text(info.Error).Style(s.FontSize(11), s.TextColor(widgets.Danger)).Selectable()
	case info.Version != "" && info.Via == "":
		ui.Text(tr("Update this CLI using its original installer.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
	case info.Latest != "" && !info.Update:
		ui.Text(tr("Up to date")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
	}
	if info.Previous != "" && info.Previous != info.Version && info.Error == "" {
		ui.Text(tr("New agent processes will use the updated CLI. Existing sessions keep running.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
	}
	if info.Command != "" && (info.Update || info.Install || info.Error != "") {
		label := tr("Update command: %s")
		if info.Install {
			label = tr("Install command: %s")
		}
		ui.Textf(label, info.Command).Style(s.FontSize(11), s.Font(widgets.MonoFont), s.TextColor(widgets.Muted)).Selectable()
	}
}
