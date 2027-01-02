package desktopui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"miya/internal/agent/cliupdate"
	"miya/internal/widgets"
)

func (app *App) agentUpdateStatus(info cliupdate.Info, installed bool) {
	if !installed {
		if info.Error != "" {
			ui.Text(info.Error).Style(s.FontSize(11), s.TextColor(widgets.Danger)).Selectable()
		}
		if info.Command != "" && (info.Install || info.Error != "") {
			ui.Textf(tr("Install command: %s"), info.Command).Style(s.FontSize(11), s.Font(widgets.MonoFont), s.TextColor(widgets.Muted)).Selectable()
		}
		return
	}
	var meta string
	if info.Version != "" {
		meta = info.Version
		if info.Previous != "" && info.Previous != info.Version {
			meta = info.Previous + " → " + info.Version
		}
	}
	switch {
	case info.Checking:
		if meta != "" {
			meta += " · " + tr("Checking for updates…")
		} else {
			meta = tr("Checking for updates…")
		}
	case info.Latest != "" && !info.Update && info.Error == "":
		if meta != "" {
			meta += " · " + tr("Up to date")
		} else {
			meta = tr("Up to date")
		}
	}
	if meta != "" {
		ui.Text(meta).Style(s.FontSize(11), s.TextColor(widgets.Muted), widgets.TabularNums)
	}
	switch {
	case info.Error != "":
		ui.Text(info.Error).Style(s.FontSize(11), s.TextColor(widgets.Danger)).Selectable()
	case info.Version != "" && info.Via == "":
		ui.Text(tr("Update this CLI using its original installer.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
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
