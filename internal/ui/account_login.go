package desktopui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/login"
	"miya/internal/widgets"
)

type AccountLoginUI struct {
	State        login.State
	Draft, Error string
	Busy         bool
	timer        *time.Timer
}

func (s *accountView) loginViews() {
	app := s.app
	cl, remote := app.C.State().Remote, app.C.RemoteHost()
	if s.logins == nil || cl != s.loginClient || remote != s.loginRemote {
		// Never send a code to a different machine after a tab/connection switch.
		s.stopLogins()
		s.loginClient, s.loginRemote = cl, remote
		s.loginDone = make(chan struct{})
		s.loginCall = app.C.AccountLoginTarget()
		s.logins = make(map[string]*AccountLoginUI)
		for _, provider := range agentmeta.SignIn() {
			s.logins[provider.UsageID] = &AccountLoginUI{}
		}
	}
	title, help := tr("Accounts on this computer"), tr("Sign in with the official CLI. Credentials are saved on this computer.")
	if remote {
		title, help = tr("Accounts on the connected server"), tr("Authorize here to sign in on the connected server. Credentials stay on that server.")
	}
	widgets.SettingsHeader(title, help, nil)
	for _, provider := range agentmeta.SignIn() {
		agent := provider.UsageID
		// TODO(mygo 1.0): NativeLoginCard no longer takes a context: give the key to the element it makes with .Key
		NativeLoginCard(agent, s.logins[agent], func(action string) { s.loginAction(agent, action) })
	}
}

func (s *accountView) stopLogins() {
	if s.loginDone != nil {
		close(s.loginDone)
		s.loginDone = nil
	}
	for agent, state := range s.logins {
		if state.timer != nil {
			state.timer.Stop()
		}
		state.Draft = ""
		if state.State.Active() && s.loginCall != nil {
			go cancelLogin(s.loginCall, agent, state.State.SessionID)
		}
	}
	s.logins = nil
}

func cancelLogin(call func(login.Request) (login.State, error), agent, sessionID string) {
	_, _ = call(login.Request{Action: "cancel", Agent: agent, SessionID: sessionID})
}

// targetChanged reports a connection switch since the logins were created.
func (s *accountView) targetChanged() bool {
	return s.app.C.State().Remote != s.loginClient || s.app.C.RemoteHost() != s.loginRemote
}

func (s *accountView) loginAction(agent, action string) {
	if s.targetChanged() {
		s.stopLogins()
		return
	}
	state := s.logins[agent]
	if state == nil || state.Busy {
		return
	}
	if state.timer != nil {
		state.timer.Stop()
	}
	req := login.Request{Agent: agent, Action: action, SessionID: state.State.SessionID, Method: agentmeta.UsageFor(agent).LoginMethod}
	if action == "submit" {
		req.Code, state.Draft = strings.TrimSpace(state.Draft), ""
	}
	state.Busy, state.Error = true, ""
	call := s.app.C.AccountLoginTarget()
	s.loginCall = call
	done := s.loginDone
	go func() {
		result, err := call(req)
		select {
		case <-done:
			if result.Active() {
				cancelLogin(call, agent, result.SessionID)
			}
			return
		default:
		}
		s.app.C.Dispatch(func() {
			// A delayed start response must not leave an abandoned native login.
			if s.logins[agent] != state || s.targetChanged() {
				if result.Active() {
					go cancelLogin(call, agent, result.SessionID)
				}
				return
			}
			state.Busy = false
			if err != nil {
				state.Error = err.Error()
				if action == "cancel" {
					state.State.Phase, state.State.Challenge, state.Draft = "cancelled", login.Challenge{}, ""
				}
				if !state.State.ExpiresAt.IsZero() && time.Now().After(state.State.ExpiresAt) {
					state.State.Phase, state.State.Challenge = "failed", login.Challenge{}
					state.State.Error = "Sign-in expired. Generate a new link."
				}
			} else {
				completed := state.State.Phase != "succeeded" && result.Phase == "succeeded"
				if result.Identity == nil {
					result.Identity = state.State.Identity
				}
				state.State = result
				if !result.Active() {
					state.Draft = ""
				}
				if completed {
					s.app.C.RefreshAccount()
					s.app.refreshUsage()
				}
			}
			if state.State.Active() {
				state.timer = time.AfterFunc(2*time.Second, func() {
					s.app.C.Dispatch(func() {
						if s.logins[agent] == state {
							s.loginAction(agent, "status")
						}
					})
				})
			}
		})
	}()
}

// NativeLoginCard is also rendered by UI tests for both hosts and themes.
func NativeLoginCard(agent string, s *AccountLoginUI, action func(string)) {
	c := ui.Current()
	provider := agentmeta.UsageFor(agent)
	name := provider.Name
	st := s.State
	widgets.SettingsCard().Gap(12).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			widgets.AgentIcon(provider.ID, 18)
			ui.Text(name).Style(style.Grow(1), style.FontSize(14), style.FontWeight(600))
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			if widgets.SmallButton(c.Key("check"), tr("Check sign-in status"), s.Busy).Label(fmt.Sprintf(tr("Check %s sign-in"), name)).Clicked() {
				action("check")
			}
		})
		text := tr("Sign-in status not checked")
		if s.Busy && st.SessionID == "" {
			text = tr("Checking sign-in status…")
		} else if id := st.Identity; id != nil {
			text = tr("Not signed in")
			if id.LoggedIn {
				text = tr("Signed in")
				for _, detail := range []string{id.Email, id.Plan, id.Method} {
					if detail != "" {
						text += " · " + detail
					}
				}
			}
		}
		ui.Text(text).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.4))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !st.Active() {
			label := tr("Generate authorization link")
			if provider.LoginMethod == "device" {
				label = tr("Generate device code")
			}
			ui.Button(label).Key("start").Label(fmt.Sprintf(tr("Sign in to %s"), name)).Disabled(s.Busy).OnClick(func() {
				action("start")
			})
		} else {
			if st.URL != "" {
				if provider.LoginMethod == "device" {
					ui.Text(st.UserCode).Style(style.Font(widgets.MonoFont), style.FontSize(22), style.FontWeight(600))
					ui.Text(tr("Open the official authorization page and enter this device code. Sign-in completes automatically here.")).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.4))
				} else {
					ui.Text(tr("Open the official authorization page, then paste the complete code shown there, including #state.")).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.4))
				}
				ui.Text(st.URL).Style(style.Width(style.Fill), style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…")).Tooltip(st.URL)
				ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
					if widgets.SmallButton(c.Key("open"), tr("Open authorization page"), false).Clicked() {
						go mygo.Shell.OpenExternal(st.URL)
					}
					if widgets.SmallButton(c.Key("copy-link"), tr("Copy link"), false).Clicked() {
						c.WriteClipboard(st.URL)
					}
					if st.UserCode != "" && widgets.SmallButton(c.Key("copy-code"), tr("Copy device code"), false).Clicked() {
						c.WriteClipboard(st.UserCode)
					}
				})
				if provider.LoginMethod == "browser" {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.Draft in a *ui.Signal and pass it
						in := ui.TextInput(&s.Draft).Password(true).Placeholder(tr("Paste authorization code#state")).Key("code").Label(fmt.Sprintf(tr("%s authorization code"), name)).Style(style.Grow(1))
						// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
						submitted := in.Submitted()
						// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
						clicked := ui.Button(tr("Submit code")).Key("submit").Disabled(s.Busy || st.Phase != "waiting" || strings.TrimSpace(s.Draft) == "").Clicked()
						if (submitted || clicked) && !s.Busy && st.Phase == "waiting" && strings.TrimSpace(s.Draft) != "" {
							action("submit")
						}
					})
				}
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				message := tr("Waiting for authorization…")
				if st.Phase == "starting" {
					message = tr("Generating sign-in link…")
				}
				if st.Phase == "submitting" {
					message = tr("Completing native sign-in…")
				}
				ui.Text(message).Style(style.Grow(1), style.FontSize(12), style.TextColor(widgets.Muted))
				if widgets.SmallButton(c.Key("cancel"), tr("Cancel sign-in"), s.Busy).Clicked() {
					action("cancel")
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.Phase == "succeeded" {
			ui.Text(tr("Sign-in completed and verified.")).Style(style.FontSize(12), style.TextColor(widgets.Success))
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, message := range []string{st.Error, s.Error} {
			if message != "" {
				ui.Text(tr(message)).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Danger), style.LineHeight(1.4))
			}
		}
	})
}
