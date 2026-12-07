package mobile

import (
	"context"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop/control"
	"miya/internal/widgets"
)

type mobileDesktopPrivacy struct {
	Available, started            bool
	Enabled, Known, Busy, polling bool
	revision                      int
	message                       string
}

func (m *App) DesktopInitPrivacy(p *MobileDesktopPage, s control.Session) {
	p.Privacy.Available = s.Pick && s.Privacy
	if p.Privacy.Available && !p.Privacy.started {
		p.Privacy.started = true
		m.desktopPollPrivacy(p)
	}
}

func (m *App) desktopPollPrivacy(p *MobileDesktopPage) {
	if !p.Privacy.Available || p.Privacy.polling {
		return
	}
	if p.Privacy.Busy {
		m.desktopAfter(p, time.Second, func() { m.desktopPollPrivacy(p) })
		return
	}
	p.Privacy.polling = true
	revision := p.Privacy.revision
	m.desktopDo(p, func(ctx context.Context) func() {
		state, err := p.Client.Privacy(ctx, nil)
		return func() {
			p.Privacy.polling = false
			if revision == p.Privacy.revision {
				if control.Status(err) == 410 {
					m.DesktopFinish(p, err.Error())
					return
				}
				if err == nil {
					p.Privacy.Enabled, p.Privacy.Known, p.Privacy.message = state.Enabled, true, ""
				} else {
					p.Privacy.Known, p.Privacy.message = false, tr("Privacy mode status is unconfirmed. Check the connection.")
				}
			}
			m.desktopAfter(p, 2*time.Second, func() { m.desktopPollPrivacy(p) })
		}
	})
}

func (m *App) DesktopSetPrivacy(p *MobileDesktopPage) {
	if !p.Pickable || !p.Privacy.Available || p.Privacy.Busy {
		return
	}
	// Even with an uncertain state, offering disable lets the person restore
	// the Mac. Enabling requires a fresh, visible desktop and known state.
	enabled := !p.Privacy.Enabled && p.Privacy.Known
	if enabled && (!p.Active || p.Image == nil || p.Unlock.Locked || p.Unlock.Busy) {
		return
	}
	p.Privacy.Busy, p.Privacy.message = true, ""
	p.Privacy.revision++
	m.desktopDo(p, func(ctx context.Context) func() {
		state, err := p.Client.Privacy(ctx, &enabled)
		return func() {
			p.Privacy.Busy = false
			if control.Status(err) == 410 {
				m.DesktopFinish(p, err.Error())
				return
			}
			if err != nil {
				p.Privacy.Known = false
				p.Privacy.message = tr("Unable to change privacy mode") + ": " + err.Error()
				return
			}
			p.Privacy.Enabled, p.Privacy.Known = state.Enabled, true
		}
	})
}

func (m *App) desktopPrivacyView(p *MobileDesktopPage) {
	if !p.Pickable || !p.Privacy.Available {
		return
	}
	pal := m.Pal
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			widgets.Icon("eye", 18, pal.ink)
			// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Privacy mode")).Style(style.FontSize(m.Font(15)), style.FontWeight(600), style.Grow(1), style.MinWidth(0))
			status := tr("Off")
			if p.Privacy.Enabled {
				status = tr("On")
			}
			if !p.Privacy.Known {
				status = tr("Checking…")
			}
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(status).Style(style.FontSize(m.Font(13)), style.TextColor(pal.muted)).ContentTransition(ui.ContentTransition{})
		})
		// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(tr("Black out your Mac displays while you keep working here. Press Control–Option–Command–P on the Mac to restore them.")).Style(style.FontSize(m.Font(13)), style.TextColor(pal.muted), style.LineHeight(1.4))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.Privacy.message != "" {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(pal.warn) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			ui.Text(p.Privacy.message).Key("message").Style(style.FontSize(m.Font(13)), style.TextColor(pal.warn), style.LineHeight(1.4)).Style(widgets.Reveal)
		}
		label := tr("Enable privacy mode")
		if p.Privacy.Enabled || !p.Privacy.Known {
			label = tr("Restore Mac displays")
		}
		disabled := p.Privacy.Busy || (!p.Privacy.Enabled && p.Privacy.Known && (!p.Active || p.Image == nil || p.Unlock.Locked || p.Unlock.Busy))
		m.pill("desktop-privacy-toggle", label, !p.Privacy.Enabled).Style(style.Width(style.Fill)).Disabled(disabled).OnClick(func() {
			defer m.Refresh()
			m.DesktopSetPrivacy(p)
		})
	})
}
