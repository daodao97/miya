package desktopui

import (
	"encoding/json"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/automation"
	"miya/internal/widgets"
)

// webhookUI is the Webhook settings pane's copy of Miya's shared inbound
// endpoint; the service owns it.
type webhookUI struct {
	View     *automation.WebhookView
	loading  bool
	loadedAt time.Time
	err      string
}

// ShowWebhookSettings opens Settings on the Webhook pane.
func (app *App) ShowWebhookSettings() {
	app.openSettings(webhookSettingsTab)
	app.Webhook.loadedAt = time.Time{}
}

func (app *App) loadWebhook(action string) {
	w := &app.Webhook
	if w.loading && action == "" {
		return
	}
	w.loading = true
	app.autoCall("automationWebhook", automation.Request{Action: action}, func(raw json.RawMessage, err error) {
		w.loading, w.loadedAt = false, time.Now()
		if err != nil {
			message := err.Error()
			if strings.Contains(strings.ToLower(message), "unknown operation") || strings.Contains(message, "Unknown automation operation") {
				message = tr("Waiting for running conversations to finish before the webhook update takes effect.")
			}
			if w.View == nil {
				w.View = &automation.WebhookView{Enabled: true, Error: message}
			} else {
				w.err = message
			}
			return
		}
		var v automation.WebhookView
		if json.Unmarshal(raw, &v) == nil {
			w.View, w.err = &v, ""
		}
	})
}

func (app *App) webhookSettings() {
	widgets.TimedView(app.track, func(after func(time.Duration)) {
		w := &app.Webhook
		if !w.loading && time.Since(w.loadedAt) > 5*time.Second {
			app.loadWebhook("")
		}
		if w.View != nil || w.loading {
			after(5 * time.Second)
		}
		widgets.WebhookSettings(w.View, func(enabled bool) {
			action := "disable"
			if enabled {
				action = "enable"
			}
			app.loadWebhook(action)
		})
		if w.err != "" {
			ui.Text(w.err).Style(s.FontSize(12), s.TextColor(widgets.Danger), s.Padding(0, 2, 0, 2))
		}
	})
}
