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
	revision     *ui.Signal[uint64]
}

func (s *AccountLoginUI) updates() *ui.Signal[uint64] {
	if s.revision == nil {
		s.revision = ui.NewSignal[uint64](0)
	}
	return s.revision
}

func (s *AccountLoginUI) changed() {
	if s.revision != nil {
		s.revision.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func applyLoginResult(state *AccountLoginUI, action string, result login.State, err error) (completed bool) {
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
		return false
	}
	completed = state.State.Phase != "succeeded" && result.Phase == "succeeded"
	if result.Identity == nil {
		result.Identity = state.State.Identity
	}
	state.State = result
	if !result.Active() {
		state.Draft = ""
	}
	return completed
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
	state.changed()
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
			completed := applyLoginResult(state, action, result, err)
			if completed {
				s.app.C.RefreshAccount()
				s.app.refreshUsage()
			}
			state.changed()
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

func browserLoginCopy(provider agentmeta.Descriptor) (help, placeholder string) {
	if provider.LoginCallbackURL {
		return tr("Open the official authorization page, then paste the authorization code or the full callback URL here."),
			tr("Paste authorization code or callback URL")
	}
	return tr("Open the official authorization page, then paste the complete code shown there, including #state."),
		tr("Paste authorization code#state")
}

// NativeLoginCard displays the sign-in state of one official CLI account.
func NativeLoginCard(agent string, state *AccountLoginUI, action func(string)) {
	ctx := ui.Current()
	provider := agentmeta.UsageFor(agent)
	name := provider.Name
	help, placeholder := browserLoginCopy(provider)
	updates := state.updates()
	read := func() login.State {
		updates.Get()
		return state.State
	}
	busy := func() bool {
		updates.Get()
		return state.Busy
	}
	draft := ui.NewSignal(state.Draft)
	ui.Watch(func() string {
		updates.Get()
		return state.Draft
	}, func(value, _ string) { draft.Set(value) })

	widgets.SettingsCard().Key(agent).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			widgets.AgentIcon(provider.ID, 18)
			ui.Text(name).Style(style.Grow(1), style.FontSize(14), style.FontWeight(600))
			widgets.SmallButton(tr("Check sign-in status"), busy).Key("check").
				Label(fmt.Sprintf(tr("Check %s sign-in"), name)).OnClick(func() { action("check") })
		})
		ui.Text(func() string {
			st := read()
			if state.Busy && st.SessionID == "" {
				return tr("Checking sign-in status…")
			}
			if st.Identity == nil {
				return tr("Sign-in status not checked")
			}
			if !st.Identity.LoggedIn {
				return tr("Not signed in")
			}
			text := tr("Signed in")
			for _, detail := range []string{st.Identity.Email, st.Identity.Plan, st.Identity.Method} {
				if detail != "" {
					text += " · " + detail
				}
			}
			return text
		}).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.4))
		ui.Show(func() bool { return read().Active() }, func() {
			ui.Show(func() bool { return read().URL != "" }, func() {
				if provider.LoginMethod == "device" {
					ui.Text(func() string { return read().UserCode }).Style(style.Font(widgets.MonoFont), style.FontSize(22), style.FontWeight(600))
					ui.Text(tr("Open the official authorization page and enter this device code. Sign-in completes automatically here.")).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.4))
				} else {
					ui.Text(help).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.4))
				}
				url := func() string { return read().URL }
				ui.Text(url).Style(style.Width(style.Fill), style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…")).Tooltip(url)
				ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
					widgets.SmallButton(tr("Open authorization page"), false).Key("open").OnClick(func() {
						go mygo.Shell.OpenExternal(state.State.URL)
					})
					widgets.SmallButton(tr("Copy link"), false).Key("copy-link").OnClick(func() {
						ctx.WriteClipboard(state.State.URL)
					})
					ui.Show(func() bool { return read().UserCode != "" }, func() {
						widgets.SmallButton(tr("Copy device code"), false).Key("copy-code").OnClick(func() {
							ctx.WriteClipboard(state.State.UserCode)
						})
					})
				})
				if provider.LoginMethod == "browser" {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						disabled := func() bool {
							return busy() || read().Phase != "waiting" || strings.TrimSpace(draft.Get()) == ""
						}
						submit := func() {
							if !disabled() {
								state.Draft = draft.Peek()
								action("submit")
							}
						}
						in := ui.TextInput(draft).Password(true).Placeholder(placeholder).OnSubmit(submit).OnChange(func() { state.Draft = draft.Peek() })
						in.Key("code").Label(fmt.Sprintf(tr("%s authorization code"), name)).Style(style.Grow(1))
						ui.Button(tr("Submit code")).Key("submit").Disabled(disabled).OnClick(submit)
					})
				}
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(func() string {
					switch read().Phase {
					case "starting":
						return tr("Generating sign-in link…")
					case "submitting":
						return tr("Completing native sign-in…")
					default:
						return tr("Waiting for authorization…")
					}
				}).Style(style.Grow(1), style.FontSize(12), style.TextColor(widgets.Muted))
				widgets.SmallButton(tr("Cancel sign-in"), busy).Key("cancel").OnClick(func() { action("cancel") })
			})
		}, func() {
			label := tr("Generate authorization link")
			if provider.LoginMethod == "device" {
				label = tr("Generate device code")
			}
			ui.Button(label).Key("start").Label(fmt.Sprintf(tr("Sign in to %s"), name)).Disabled(busy).OnClick(func() { action("start") })
		})
		ui.Show(func() bool { return read().Phase == "succeeded" }, func() {
			ui.Text(tr("Sign-in completed and verified.")).Style(style.FontSize(12), style.TextColor(widgets.Success))
		})
		for _, message := range []func() string{func() string { return read().Error }, func() string { updates.Get(); return state.Error }} {
			ui.Show(func() bool { return message() != "" }, func() {
				ui.Text(func() string { return tr(message()) }).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Danger), style.LineHeight(1.4))
			})
		}
	})
}
