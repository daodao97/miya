package widgets

import (
	"github.com/egoist/mygo/ui"

	"miya/internal/prefs"
)

func NotificationSettings(_ bool) {
	options := []struct{ key, en, enHelp string }{
		{"completion", tr("Task finished"), tr("Notify when a conversation finishes its turn.")},
		{"waiting", tr("Waiting for approval"), tr("Notify when an action needs your approval.")},
	}
	rows := make([]func(), 0, len(options))
	for _, option := range options {
		option := option
		rows = append(rows, func() {
			label := option.en
			on := ui.NewSignal(prefs.Load("notifications-"+option.key) != "off")
			SettingRow(label, option.enHelp, func() {
				ui.Switch(on, "").Key(option.key).Label(label).OnChange(func() {
					value := "off"
					if on.Peek() {
						value = "on"
					}
					prefs.Save("notifications-"+option.key, value)
				})
			})
		})
	}
	SettingsGroup(tr("Notifications"),
		tr("Phone notifications in the background need Miya's APNs key on the sending side and permission on the phone."),
		rows...)
}
