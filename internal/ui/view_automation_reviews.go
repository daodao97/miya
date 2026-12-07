package desktopui

import (
	"encoding/json"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/automation"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

// automationReviews lists the actions an automation sent for review, to
// approve or deny, and what the person allowed it, to revoke.
func (app *App) automationReviews(v automation.View) {

	if len(v.Reviews) == 0 && len(v.Grants) == 0 {
		return
	}
	call := func(review, action, scope string) {
		app.autoCall("automationReview", automation.Request{Review: review, Action: action, Scope: scope}, func(_ json.RawMessage, err error) {
			if err != nil {
				app.Autos.err = err.Error()
			}
			app.loadAutomations()
		})
	}
	for _, r := range v.Reviews {
		ui.Column().Key("review:"+r.ID).Style(s.Width(s.Fill), s.Gap(8), s.Padding(12), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				widgets.Icon("shield-check", 14, autoBad)
				ui.Text(tr("Waiting for your review")).Style(s.FontSize(13), s.FontWeight(600), s.Grow(1), s.MinWidth(0))
				ui.Text(automation.FormatTime(r.Requested)).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.NoShrink(true))
			})
			ui.Text(r.Action).Style(s.FontSize(13), s.Width(s.Fill))
			if r.Dir != "" {
				ui.Textf(tr("Runs in %s"), r.Dir).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			}
			if r.Instructions != "" {
				ui.Textf(tr("Its instructions: %s"), textutil.ClipRunes(r.Instructions, 300)).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.Width(s.Fill))
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("").Style(s.Grow(1))
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				widgets.Quiet().Key("deny").Style(s.PaddingX(8)).Label(tr("Deny")).Children(func() {
					ui.Text(tr("Deny")).Style(s.FontSize(12))
				}).OnClick(func() {
					defer app.Bump()
					call(r.ID, "deny", "")
				})
				if r.Key != "" && r.Key != r.Action {
					kind := fmt.Sprintf(tr("Approve all %s for 7 days"), r.Key)
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					widgets.Quiet().Key("kind").Style(s.PaddingX(8)).Label(kind).Children(func() {
						ui.Text(kind).Style(s.FontSize(12))
					}).OnClick(func() {
						defer app.Bump()
						call(r.ID, "approve", automation.ScopeKind)
					})
					if r.Project != "" {
						project := fmt.Sprintf(tr("Approve all %s in this project for 7 days"), r.Key)
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						widgets.Quiet().Key("project").Style(s.PaddingX(8)).Label(project).Children(func() {
							ui.Text(project).Style(s.FontSize(12))
						}).OnClick(func() {
							defer app.Bump()
							call(r.ID, "approve", automation.ScopeProject)
						})
					}
				}
				ui.PrimaryButton(tr("Approve once")).Key("once").OnClick(func() {
					defer app.Bump()
					call(r.ID, "approve", automation.ScopeOnce)
				})
			})
		})
	}
	if len(v.Grants) == 0 {
		return
	}
	ui.Column().Key("grants").Style(s.Width(s.Fill), s.Gap(6), s.Padding(12), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(10)).Children(func() {
		ui.Text(tr("Allowed actions")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
		for _, g := range v.Grants {
			text := fmt.Sprintf(tr("Allowed %s until %s"), g.Key, automation.FormatTime(g.Expires))
			if g.Scope == automation.ScopeOnce {
				text = fmt.Sprintf(tr("Allowed once until %s: %s"), automation.FormatTime(g.Expires), g.Action)
			}
			if g.Scope == automation.ScopeProject {
				text = fmt.Sprintf(tr("Allowed %s in %s until %s"), g.Key, g.Project, automation.FormatTime(g.Expires))
			}
			ui.Row().Key("grant:"+g.Review).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(text).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				widgets.Quiet().Key("revoke").Style(s.PaddingX(8)).Label(tr("Revoke")).Children(func() {
					ui.Text(tr("Revoke")).Style(s.FontSize(12))
				}).OnClick(func() {
					defer app.Bump()
					call(g.Review, "revoke", "")
				})
			})
		}
	})
}
