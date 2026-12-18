package desktopui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/account"
	agentusage "miya/internal/agent/quota"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/widgets"
)

func usageResetExpiryText(r *account.ResetCreditsSummary) (string, string) {
	if r == nil || r.AvailableCount == 0 {
		return tr("No reset cards available"), ""
	}
	if len(r.Credits) == 0 {
		return tr("Expiration unavailable"), ""
	}
	var details []string
	for i, card := range r.Credits {
		when := tr("No expiration")
		if card.ExpiresAt != nil {
			when = time.Unix(*card.ExpiresAt, 0).Local().Format("2006-01-02 15:04") + tr(" expires")
		}
		details = append(details, fmt.Sprintf(tr("Card %d: %s"), i+1, when))
	}
	if len(r.Credits) != r.AvailableCount {
		return fmt.Sprintf(tr("Expiration available for %d / %d cards"), len(r.Credits), r.AvailableCount), strings.Join(details, "\n")
	}
	text := tr("No expiration")
	if at := r.Credits[0].ExpiresAt; at != nil {
		text = tr("Next expiration ") + time.Unix(*at, 0).Local().Format("01-02 15:04")
	}
	return text, strings.Join(details, "\n")
}

func sameUsageReading(a, b agentusage.Reading) bool {
	if a.Agent != b.Agent {
		return false
	}
	if a.ProfileID != "" || b.ProfileID != "" {
		return a.ProfileID == b.ProfileID
	}
	if a.Home != "" || b.Home != "" {
		return a.Home == b.Home
	}
	return true
}

func (d *DesktopUsage) resetMessageFor(r agentusage.Reading) string {
	if d == nil || d.resetMessage == "" {
		return ""
	}
	if d.resetReading.Agent != "" && !sameUsageReading(d.resetReading, r) {
		return ""
	}
	return d.resetMessage
}

func (d *DesktopUsage) hasResetRetry(r agentusage.Reading) bool {
	return d != nil && d.resetRetry && d.ResetAttempt != nil && d.ResetAttempt.AccountKey == r.AccountKey && d.ResetAttempt.Home == r.Home
}

func (d *DesktopUsage) showResetControls(r agentusage.Reading) bool {
	return r.Resets != nil && (r.Resets.AvailableCount > 0 || d.hasResetRetry(r))
}

func (d *DesktopUsage) showUsageResetSection(r agentusage.Reading) bool {
	if d == nil {
		return false
	}
	return d.showResetControls(r) || d.resetMessageFor(r) != ""
}

func (a *App) usageResetSection(r agentusage.Reading, compact bool) {
	d := a.Usage
	if !d.showUsageResetSection(r) {
		return
	}
	msg := d.resetMessageFor(r)
	showControls := d.showResetControls(r)
	retry := d.hasResetRetry(r)

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(0.5), s.Background(s.Palette.Border))
		if showControls {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				widgets.Icon("refresh", 13, s.Palette.TextMuted)
				ui.Textf(tr("%d reset cards"), r.Resets.AvailableCount).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Palette.Text), s.Grow(1))
				label := tr("Use a card…")
				if retry {
					label = tr("Retry reset…")
				}
				if d.Resetting {
					label = tr("Using card…")
				}
				button := ui.Button(label).Label(tr("Use Codex reset")).Disabled(d.Busy || r.Error != "" || r.AccountKey == "" || r.Home == "" || r.Resets.AvailableCount == 0 && !retry)
				if compact {
					button.Style(s.FontSize(11)).Style(s.Height(25)).Style(s.Padding(0, 8))
				}
				button.OnClick(func() {
					a.beginUsageReset(r)
				})
			})
			text, details := usageResetExpiryText(r.Resets)
			ui.Text(text).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted)).Tooltip(details)
		}
		if msg != "" {
			ui.Text(msg).Style(s.Width(s.Fill), s.FontSize(11), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted))
		}
	})
}

func (a *App) beginUsageReset(r agentusage.Reading) {
	d := a.Usage
	if d == nil || d.closed || d.Busy {
		return
	}
	if !d.resetRetry || d.ResetAttempt == nil || d.ResetAttempt.AccountKey != r.AccountKey || d.ResetAttempt.Home != r.Home {
		attempt, err := agentusage.NewResetAttempt(r)
		if err != nil {
			d.resetMessage = err.Error()
			a.invalidateUsageViews()
			return
		}
		d.ResetAttempt = &attempt
		d.resetRetry = false
	}
	d.resetReading, d.ResetOpen = r, true
	a.invalidateUsageViews()
}

func (a *App) usageResetConfirmation(_ agentusage.Reading) {
	d := a.Usage
	if d == nil || d.ResetAttempt == nil {
		return
	}
	r := d.resetReading

	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		title := tr("Use a Codex reset card?")
		if d.resetRetry {
			title = tr("Retry the last reset?")
		}
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(s.Palette.Text))
		if r.Account != "" {
			ui.Text(r.Account).Style(s.Width(s.Fill), s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…")).Tooltip(r.Account)
		}
		body := tr("Uses 1 card to reset eligible quota cycles. This cannot be undone.")
		if d.resetRetry {
			body = tr("The last result is unconfirmed. Retrying the same operation will not use another card.")
		}
		ui.Text(body).Style(s.Width(s.Fill), s.FontSize(11), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted))
		selection := tr("Codex will select an available card.")
		if d.resetRetry {
			selection = tr("Only retries the last confirmed operation without selecting another card.")
		} else if d.ResetAttempt.CreditID != "" {
			selection = tr("Uses the card that expires soonest.")
			if text, _ := usageResetExpiryText(r.Resets); text != "" {
				selection += "\n" + text
			}
		}
		ui.Text(selection).Style(s.Width(s.Fill), s.FontSize(11), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted))
		if d.resetMessage != "" && d.resetRetry {
			ui.Text(d.resetMessage).Style(s.Width(s.Fill), s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(tr("Cancel")).Label(tr("Cancel Codex reset")).Disabled(d.Resetting).OnClick(func() {
				d.ResetOpen = false
				a.invalidateUsageViews()
			})
			label := tr("Confirm")
			if d.resetRetry {
				label = tr("Retry operation")
			}
			if d.Resetting {
				label = tr("Using card…")
			}
			ui.Button(label).Label(tr("Confirm Codex reset")).Disabled(d.Busy).OnClick(func() {
				a.consumeUsageReset()
			})
		})
	})
}

func (a *App) consumeUsageReset() {
	d := a.Usage
	if d == nil || d.closed || d.Busy || !d.ResetOpen || d.ResetAttempt == nil {
		return
	}
	if d.timer != nil {
		d.timer.Stop()
	}
	d.Busy, d.Resetting = true, true
	attempt := *d.ResetAttempt
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	a.invalidateUsageViews()
	var cl *svcclient.Client
	var target agentusage.Target
	if a.C != nil && a.C.RemoteHost() {
		cl = a.C.State().Remote
	} else if a.C != nil {
		for _, t := range usageTargetsFromProfiles(a.C.ProfileViews()) {
			if (attempt.ProfileID != "" && t.ProfileID == attempt.ProfileID) || (attempt.Home != "" && t.Home == attempt.Home) {
				target = t
				break
			}
		}
	}
	go func() {
		defer cancel()
		var result agentusage.ResetResult
		var err error
		if cl == nil {
			if target.ProfileID != "" || target.Home != "" {
				result, err = quotaService().ResetProfile(ctx, target, attempt)
			} else {
				result, err = quotaService().Reset(ctx, attempt)
			}
		} else {
			err = cl.Call("host", svcproto.HostRequest{Action: "usage-reset", Reset: &attempt}, &result)
		}
		mygo.RunOnMain(func() {
			if d.closed {
				return
			}
			d.Busy, d.Resetting, d.cancel = false, false, nil
			if err != nil {
				d.resetRetry, d.resetMessage = true, err.Error()
			} else {
				d.resetRetry, d.ResetOpen, d.ResetAttempt = false, false, nil
				d.resetMessage = usageResetOutcome(result.Outcome)
				if result.Reading.Error != "" {
					d.resetMessage += tr("; failed to read quota, please refresh")
				}
				found := false
				for i := range d.Readings {
					if sameUsageReading(d.Readings[i], result.Reading) {
						d.Readings[i], found = result.Reading, true
					}
				}
				if !found {
					d.Readings = append(d.Readings, result.Reading)
				}
				a.syncUsageTray()
			}
			d.timer = time.AfterFunc(3*time.Minute, func() { mygo.RunOnMain(a.refreshUsage) })
			a.invalidateUsageViews()
		})
	}()
}

func usageResetOutcome(outcome string) string {
	switch outcome {
	case "reset":
		return tr("Used 1 reset card. Quota updated.")
	case "alreadyRedeemed":
		return tr("The last reset completed. No additional card used.")
	case "nothingToReset":
		return tr("No eligible cycles to reset. No card used.")
	case "noCredit":
		return tr("No reset cards left for this account")
	}
	return tr("Refresh to check reset card status")
}
