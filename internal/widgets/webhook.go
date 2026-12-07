package widgets

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"miya/internal/automation"
	"miya/internal/textutil"
)

// WebhookTone sorts a delivery by how it went, for its status dot.
type WebhookTone int

const (
	// WebhookUnrouted reached Miya but no automation took it.
	WebhookUnrouted WebhookTone = iota
	// WebhookDelivered woke, queued or was gathered by an automation.
	WebhookDelivered
	// WebhookProblem failed to route or to start.
	WebhookProblem
)

func WebhookMessageTone(m automation.WebhookMessage) WebhookTone {
	if len(m.Routes) == 0 {
		if m.Detail != "" && m.Detail != "No matching automation" {
			return WebhookProblem
		}
		return WebhookUnrouted
	}
	tone := WebhookUnrouted
	for _, r := range m.Routes {
		switch r.Outcome {
		case automation.WakeFailed, automation.WakeDropped:
			return WebhookProblem
		case automation.WakeStarted, automation.WakeQueued, automation.WakeGathered:
			tone = WebhookDelivered
		}
	}
	return tone
}

// RecentWebhookMessages returns up to n messages, newest first.
func RecentWebhookMessages(v automation.WebhookView, n int) []automation.WebhookMessage {
	out := make([]automation.WebhookMessage, 0, min(n, len(v.Messages)))
	for i := len(v.Messages) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, v.Messages[i])
	}
	return out
}

// WebhookToneColor is the dot color of a delivery, given the page's ok
// and muted colors.
func WebhookToneColor(t WebhookTone, ok, muted s.Color) s.Color {
	switch t {
	case WebhookDelivered:
		return ok
	case WebhookProblem:
		return webhookBad
	}
	return muted
}

// WebhookStatusColor colors the endpoint's state: ready, broken, or off
// and still registering.
func WebhookStatusColor(v automation.WebhookView, ok, muted s.Color) s.Color {
	switch {
	case !v.Enabled:
		return muted
	case v.Error != "":
		return webhookBad
	case v.URL != "":
		return ok
	}
	return webhookWait
}

// WebhookHelp explains the shared address wherever it is shown.
func WebhookHelp() string {
	return tr("Webhook address for scripts, CI and other services. Matching automations wake on the messages it receives.")
}

var webhookOK = s.Hex("#15803d")

var webhookBad = s.Hex("#dc2626")

var webhookWait = s.Hex("#b45309")

// Dot is a small filled status circle.
func Dot(color s.Color, size float32) ui.Element {
	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size/2), s.Background(color))
}

// WebhookSettings is the desktop Settings pane for Miya's shared inbound
// address. Automations are one consumer of it; the phone and the desktop
// both show what arrived.
func WebhookSettings(v *automation.WebhookView, toggle func(bool)) {
	c := ui.Current()
	if v == nil {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(0, 2, 0, 2)).Children(func() {
			ui.Spinner().Style(s.FontSize(12))
			ui.Text(tr("Loading…")).Style(s.FontSize(12), s.TextColor(Muted))
		})
		return
	}
	SettingsHeader(tr("Miya webhook"), WebhookHelp(), nil)
	rows := []func(){func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(16)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(tr("Enable webhook")).Style(s.FontSize(13), s.TextColor(Ink))
				ui.Row().Style(s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
					Dot(WebhookStatusColor(*v, webhookOK, Muted), 7)
					ui.Text(v.Status()).Style(s.FontSize(11), s.TextColor(Muted), s.MinWidth(0))
				})
			})
			if toggle != nil {
				enabled := ui.NewSignal(v.Enabled)
				ui.Switch(enabled, "").Key("enabled").Style(s.NoShrink(true)).Label(tr("Enable webhook")).OnChange(func() {
					toggle(enabled.Peek())
				})
			}
		})
	}}
	if v.URL != "" {
		rows = append(rows, func() {
			ui.Text(tr("Address")).Style(s.FontSize(11), s.TextColor(Muted))
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Padding(9, 11), s.Radius(8), s.Background(Bubble)).Children(func() {
					ui.Text(v.URL).Style(s.FontSize(12), s.Font(MonoFont), s.LineHeight(1.5)).Selectable()
				})
				SmallButton(tr("Copy webhook URL"), false).Key("copy-webhook-url").Style(s.NoShrink(true)).OnClick(func() {
					c.WriteClipboard(v.URL)
				})
			})
		})
	}
	SettingsGroup("", tr("POST text or JSON to this URL while Miya is online."), rows...)

	messages := RecentWebhookMessages(*v, 8)
	if len(messages) == 0 {
		SettingsGroup(tr("Recent messages"), "", func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				Icon("message-circle", 15, Muted)
				ui.Text(tr("No messages yet")).Style(s.FontSize(12), s.TextColor(Muted))
			})
		})
		return
	}
	rows = make([]func(), 0, len(messages))
	for _, message := range messages {
		message := message
		rows = append(rows, func() {
			ui.Row().Key(message.ID).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10), s.Align(s.Start)).Children(func() {
				Dot(WebhookToneColor(WebhookMessageTone(message), webhookOK, Muted), 7).Style(s.Margin(5, 0, 0, 0))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(12), s.Align(s.Start)).Children(func() {
						ui.Text(automation.WebhookDeliveryText(message)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(Ink), s.MaxLines(3))
						ui.Text(automation.FormatTime(message.At)).Style(s.NoShrink(true), s.FontSize(11), s.TextColor(Muted), s.SingleLine(true))
					})
					ui.Text(textutil.ClipRunes(message.Data, 240)).Style(s.FontSize(11), s.Font(MonoFont), s.TextColor(Muted), s.LineHeight(1.5), s.MaxLines(2)).Selectable()
				})
			})
		})
	}
	SettingsGroup(tr("Recent messages"), "", rows...)
}
