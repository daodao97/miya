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
	"miya/internal/agent/profile"
	"miya/internal/textutil"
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

func (s *accountView) ensureLoginTarget() {
	app := s.app
	if app == nil || app.C == nil {
		return
	}
	cl, remote := app.C.State().Remote, app.C.RemoteHost()
	if s.loginDone == nil || cl != s.loginClient || remote != s.loginRemote {
		// Never send a code to a different machine after a tab/connection switch.
		s.stopLogins()
		s.loginClient, s.loginRemote = cl, remote
		s.loginDone = make(chan struct{})
		s.loginCall = app.C.AccountLoginTarget()
		s.logins = make(map[string]*AccountLoginUI)
		for _, provider := range agentmeta.SignIn() {
			s.logins[provider.UsageID] = &AccountLoginUI{}
		}
		s.profileLogins = make(map[string]*AccountLoginUI)
		s.profileLoginAgent = make(map[string]string)
		s.profileChecked = make(map[string]bool)
	}
}

func (s *accountView) profileLoginState(profileID string) *AccountLoginUI {
	s.ensureLoginTarget()
	pid := strings.TrimSpace(profileID)
	if s.profileLogins == nil {
		s.profileLogins = make(map[string]*AccountLoginUI)
	}
	st := s.profileLogins[pid]
	if st == nil {
		st = &AccountLoginUI{}
		s.profileLogins[pid] = st
	}
	return st
}

func (s *accountView) ensureProfileLoginChecked(agentID, profileID string) {
	pid := strings.TrimSpace(profileID)
	if pid == "" || agentmeta.For(agentID).LoginMethod == "" {
		return
	}
	s.ensureLoginTarget()
	if s.profileChecked[pid] {
		return
	}
	s.profileChecked[pid] = true
	s.profileLoginAction(agentID, pid, "check")
}

// agy can switch accounts outside Miya. Recheck when the user returns to
// settings, without polling on each render or interrupting an OAuth flow.
func (s *accountView) invalidateAntigravityLogins() {
	for pid, st := range s.profileLogins {
		if s.profileLoginAgent[pid] == agentmeta.Antigravity && !st.Busy && !st.State.Active() {
			delete(s.profileChecked, pid)
		}
	}
}

func (s *accountView) refreshAllNativeProfiles() {
	if s.app == nil || s.app.C == nil {
		return
	}
	s.ensureLoginTarget()
	for _, v := range s.app.C.ProfileViews() {
		if v.Archived || !v.Enabled || v.AuthMode != profile.AuthNative {
			continue
		}
		if agentmeta.For(v.Agent).LoginMethod == "" {
			continue
		}
		s.profileChecked[v.ID] = true
		s.profileLoginAction(v.Agent, v.ID, "check")
	}
}

func (s *accountView) profileEmail(v profile.View) string {
	if v.AuthMode != profile.AuthNative {
		return ""
	}
	desc := agentmeta.For(v.Agent)
	if desc.LoginMethod == "" {
		return ""
	}
	if s.profileLogins != nil {
		if st := s.profileLogins[v.ID]; st != nil && st.State.Identity != nil && st.State.Identity.LoggedIn {
			if email := strings.TrimSpace(st.State.Identity.Email); email != "" {
				return email
			}
		}
	}
	// A cached usage reading can predate an agy account switch or sign-out,
	// or belong to a different profile of the same agent.
	if v.Agent == agentmeta.Antigravity {
		return ""
	}
	if v.Legacy && s.app != nil && s.app.C != nil {
		if v.Agent == agentmeta.Codex {
			if id := s.app.C.State().AccountState.Identity; id != nil && strings.TrimSpace(id.Email) != "" {
				return strings.TrimSpace(id.Email)
			}
		}
		if desc.UsageID != "" {
			if acct := strings.TrimSpace(s.app.EnsureUsage().reading(desc.UsageID).Account); acct != "" {
				return acct
			}
		}
	}
	return ""
}

func (s *accountView) profileLoginAction(agentID, profileID, action string) {
	if s.targetChanged() {
		s.stopLogins()
		return
	}
	desc := agentmeta.For(agentID)
	if desc.LoginMethod == "" {
		return
	}
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return
	}
	state := s.profileLoginState(pid)
	if state == nil || state.Busy {
		return
	}
	if action == "check" && agentID == agentmeta.Antigravity {
		state.State.Identity = nil
	}
	if state.timer != nil {
		state.timer.Stop()
	}
	if s.profileLoginAgent == nil {
		s.profileLoginAgent = make(map[string]string)
	}
	s.profileLoginAgent[pid] = desc.UsageID
	req := login.Request{
		Agent:     desc.UsageID,
		ProfileID: pid,
		Action:    action,
		SessionID: state.State.SessionID,
		Method:    desc.LoginMethod,
	}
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
				cancelLogin(call, desc.UsageID, result.SessionID)
			}
			return
		default:
		}
		s.app.C.Dispatch(func() {
			if s.profileLogins[pid] != state || s.targetChanged() {
				if result.Active() {
					go cancelLogin(call, desc.UsageID, result.SessionID)
				}
				return
			}
			completed := applyLoginResult(state, action, result, err)
			if completed {
				s.app.C.RefreshAccount()
				s.app.refreshUsage()
			}
			state.changed()
			s.app.Bump()
			if state.State.Active() {
				state.timer = time.AfterFunc(2*time.Second, func() {
					s.app.C.Dispatch(func() {
						if s.profileLogins[pid] == state {
							s.profileLoginAction(agentID, pid, "status")
						}
					})
				})
			}
		})
	}()
}

func (s *accountView) nativeAccountsOverview() {
	app := s.app
	s.ensureLoginTarget()
	title, help := tr("Official accounts"), tr("Accounts authorized with official CLIs across your Agent profiles. Manage or sign in under Agents → Profiles.")
	if app.C.RemoteHost() {
		title, help = tr("Official accounts on the connected server"), tr("Accounts authorized with official CLIs on the connected server. Manage or sign in under Agents → Profiles.")
	}

	var nativeProfiles []profile.View
	for _, v := range app.C.ProfileViews() {
		if v.Archived || !v.Enabled || v.AuthMode != profile.AuthNative {
			continue
		}
		if agentmeta.For(v.Agent).LoginMethod == "" {
			continue
		}
		nativeProfiles = append(nativeProfiles, v)
	}
	sortProfileViews(nativeProfiles)

	rows := make([]func(), 0, len(nativeProfiles)+1)
	for _, v := range nativeProfiles {
		s.ensureProfileLoginChecked(v.Agent, v.ID)
		rows = append(rows, func() {
			s.nativeAccountRow(v)
		})
	}
	if len(rows) == 0 {
		rows = append(rows, func() {
			widgets.MutedText(tr("No official CLI profiles enabled. Add or enable a native sign-in profile in Settings → Agents."))
		})
	}

	widgets.SettingsGroupActions(title, help, func() {
		widgets.SmallButton(tr("Refresh"), false).Key("refresh-native-accounts").OnClick(func() {
			defer app.Bump()
			s.refreshAllNativeProfiles()
			app.C.RefreshAccount()
			app.refreshUsage()
		})
	}, rows...)
}

func (s *accountView) nativeAccountRow(v profile.View) {
	app := s.app
	st := s.profileLoginState(v.ID)
	updates := st.updates()
	updates.Get()

	email := s.profileEmail(v)
	var plan, method string
	loggedIn := email != ""
	if st.State.Identity != nil {
		loggedIn = st.State.Identity.LoggedIn || loggedIn
		plan = strings.TrimSpace(st.State.Identity.Plan)
		method = strings.TrimSpace(st.State.Identity.Method)
	}
	if plan == "" && v.Legacy {
		desc := agentmeta.For(v.Agent)
		if desc.UsageID != "" {
			plan = strings.TrimSpace(app.EnsureUsage().reading(desc.UsageID).Plan)
		}
	}

	ui.Row().Key("native-account:"+v.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(28), style.Height(28), style.NoShrink(true), style.Radius(7), style.Background(widgets.Bubble), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			widgets.AgentIcon(v.Agent, 16)
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Text(textutil.FirstNonEmpty(v.Name, v.ID)).Style(style.FontSize(13), style.FontWeight(500), style.TextColor(widgets.Ink))
				if v.Default {
					badge(tr("Default"))
				}
				if plan != "" {
					badge(plan)
				}
				if st.Busy && st.State.SessionID == "" {
					badge(tr("Checking…"))
				} else if loggedIn {
					badge(tr("Signed in"))
				} else if st.State.Identity != nil {
					badge(tr("Not signed in"))
				}
			})
			var detail string
			switch {
			case email != "":
				detail = email
				if method != "" {
					detail += " · " + method
				}
			case st.Busy && st.State.SessionID == "":
				detail = tr("Checking sign-in status…")
			case loggedIn:
				detail = textutil.FirstNonEmpty(method, tr("Signed in"))
			case st.State.Identity != nil:
				detail = tr("Not signed in — authorize in Agents → Profiles")
			default:
				detail = tr("Sign-in status not checked")
			}
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.SingleLine(true), style.Ellipsis("…")).Selectable()
		})
		widgets.SmallButton(tr("Manage in Profiles"), false).Key("manage:" + v.ID).OnClick(func() {
			defer app.Bump()
			app.openSettings(AgentsSettingsTab)
			app.profileActionErr = ""
			app.profileEdit = newProfileEditor(v, app.C.ProfileUsage(v.ID), v.Agent)
		})
	})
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
	for pid, state := range s.profileLogins {
		if state.timer != nil {
			state.timer.Stop()
		}
		state.Draft = ""
		if state.State.Active() && s.loginCall != nil {
			agent := s.profileLoginAgent[pid]
			go cancelLogin(s.loginCall, agent, state.State.SessionID)
		}
	}
	s.logins = nil
	s.profileLogins = nil
	s.profileLoginAgent = nil
	s.profileChecked = nil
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

const codexDeviceAuthSettingsURL = "https://chatgpt.com/settings/security#security-device-code-sign-in"

func codexDeviceAuthTip(ctx *ui.Context, open func(string)) {
	if open == nil {
		open = func(link string) { go mygo.Shell.OpenExternal(link) }
	}
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(4)).Children(func() {
		ui.Text(tr("Enable device code sign-in for Codex, Excel, PowerPoint, and Word in ChatGPT security settings.")).
			Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.4))
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(4)).Children(func() {
			ui.ButtonBase().Key("open-security-settings").
				Label(codexDeviceAuthSettingsURL).
				Tooltip(codexDeviceAuthSettingsURL).
				Style(
					style.Direction(style.Horizontal),
					style.Align(style.Center),
					style.Gap(3),
					style.MinWidth(0),
					style.Padding(0),
					style.Background(style.Transparent),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Opacity(0.8)),
					style.Pressed(style.Opacity(0.65)),
				).
				OnClick(func() { open(codexDeviceAuthSettingsURL) }).
				Children(func() {
					ui.Text(codexDeviceAuthSettingsURL).Style(
						style.MinWidth(0),
						style.FontSize(11),
						style.TextColor(widgets.Accent),
						style.SingleLine(true),
						style.Ellipsis("…"),
					)
					widgets.Icon("arrow-up-right", 12, widgets.Accent)
				})
			widgets.Quiet().Key("copy-security-settings").
				Label(tr("Copy ChatGPT security settings link")).
				Tooltip(tr("Copy link")).
				Style(style.Width(22), style.Height(22), style.Padding(0), style.Radius(5), style.Justify(style.Center), style.NoShrink(true)).
				OnClick(func() {
					if ctx != nil {
						ctx.WriteClipboard(codexDeviceAuthSettingsURL)
					}
				}).
				Children(func() {
					widgets.Icon("copy", 13, widgets.Muted)
				})
		})
	})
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
			if provider.ID == agentmeta.Codex {
				codexDeviceAuthTip(ctx, nil)
			}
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
			if provider.ID == agentmeta.Codex {
				ui.Show(func() bool {
					id := read().Identity
					return id == nil || !id.LoggedIn
				}, func() {
					codexDeviceAuthTip(ctx, nil)
				})
			}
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
