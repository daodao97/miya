package desktopui

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/cliupdate"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

//go:embed assets/brand/icon.png
var miyaBrandIconPNG []byte

var (
	miyaBrandIconOnce sync.Once
	miyaBrandIconImg  ui.ImageSource
)

func miyaBrandIcon() ui.ImageSource {
	miyaBrandIconOnce.Do(func() {
		if img, err := ui.DecodeImage(miyaBrandIconPNG); err == nil {
			miyaBrandIconImg = img
		}
	})
	return miyaBrandIconImg
}

const (
	firstLaunchWidth  = 640
	firstLaunchHeight = 460
)

func (fl *FirstLaunch) openWindow() *mygo.Window {
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:             "Miya",
		Width:             firstLaunchWidth,
		Height:            firstLaunchHeight,
		DisableResize:     true,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		BackgroundColor:   windowBackground(fl.app),
		Content:           ui.View(fl.Render),
	})
	fl.window = w
	remove := uiruntime.AddCompanionWindow(w)
	fl.closeWindow = func() {
		if !w.IsDestroyed() {
			w.Close()
		}
	}
	w.OnClosed(func() {
		remove()
		if fl.window == w {
			fl.window = nil
		}
		fl.Cleanup()
		// Closing the onboarding window without finishing exits cleanly
		// rather than leaving the app running with no window.
		if !fl.finished && !fl.app.quitting {
			mygo.App.Quit()
		}
	})
	if !fl.started {
		fl.Begin()
	}
	w.Focus()
	return w
}

func (fl *FirstLaunch) Render() {
	c := ui.Current()
	fl.viewContext.Store(c)
	ui.OnCleanup(func() { fl.viewContext.CompareAndSwap(c, nil) })
	widgets.UseInterfaceLanguage()
	fl.app.ApplyAppearance()
	c.SetTheme(fl.app.Theme)
	ui.Dynamic(func() {
		fl.app.track()
		fl.syncAgentTransitions()

		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(widgets.Canvas), style.TextColor(widgets.Ink), style.FontSize(13)).Children(func() {
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			ui.Column().Key(fmt.Sprint("fl-step:", fl.step)).Style(style.Width(style.Fill), style.Height(style.Fill)).Style(widgets.CrossFade).Children(func() {
				switch fl.step {
				case flOpening:
					fl.renderOpening()
				case flFailed:
					fl.renderFailed()
				case flAgents:
					fl.renderAgents()
				case flRemote:
					fl.renderRemote()
				case flProject:
					fl.renderProject()
				case flDone:
					fl.renderDone()
				}
			})
		})
	})
}

func (fl *FirstLaunch) renderBrandIcon(size, radius float32) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if img := miyaBrandIcon(); img != nil {
		ui.Box().Style(style.Width(size), style.Height(size), style.Radius(radius), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
			ui.Image(func() ui.ImageSource { return img }).Style(style.Width(size), style.Height(size))
		})
		return
	}
	ui.Box().Style(style.Width(size), style.Height(size), style.Radius(radius), style.Background(widgets.Bubble), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
		ui.Text("M").Style(style.FontSize(size*0.5), style.FontWeight(700), style.TextColor(widgets.Ink))
	})
}

func (fl *FirstLaunch) renderHeader(title, subtitle string) {
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(26, 32, 12, 32), style.Gap(8)).DragWindow().Children(func() {
		fl.renderBrandIcon(34, 8)
		ui.Text(title).Style(style.FontSize(18), style.FontWeight(600), style.TextColor(widgets.Ink))
		if subtitle != "" {
			ui.Text(subtitle).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.45))
		}
	})
}

func (fl *FirstLaunch) renderOpening() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(14), style.Padding(32)).DragWindow().Children(func() {
		fl.renderBrandIcon(68, 16)
		ui.Text("Miya").Style(style.FontSize(22), style.FontWeight(600), style.TextColor(widgets.Ink))
		ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner().Style(style.FontSize(13))
			ui.Text(tr("Checking your environment…")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		})
	})
}

func (fl *FirstLaunch) renderFailed() {

	fl.renderHeader(tr("Background service did not start"), "")
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(0, 48), style.Gap(10)).Children(func() {
		widgets.Icon("alert-circle", 28, widgets.Danger)
		ui.Text(fl.failReason).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.5))
	})
	fl.renderFooter(func() {
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		widgets.Quiet().Key("fl-failed-remote").Label(tr("Connect to a remote server")).Children(func() {
			widgets.Icon("server", 14, widgets.Muted)
			ui.Text(tr("Connect to a remote server")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		}).OnClick(func() {
			fl.OpenRemote()
		})
	}, func() {
		ui.PrimaryButton(tr("Retry")).Key("fl-retry").OnClick(func() {
			fl.Begin()
		})
	})
}

func (fl *FirstLaunch) renderAgents() {

	shown, hiddenCount := fl.visibleAgents()
	updates := fl.app.C.AgentUpdates()
	updating := fl.app.C.AgentUpdateBusy()

	installedCount := 0
	for _, a := range fl.app.C.Agents() {
		if a.Installed() {
			installedCount++
		}
	}
	title := tr("Agents on this computer")
	subtitle := tr("Miya runs your installed coding agents. Install or sign in below, or continue anytime.")
	switch {
	case installedCount == 0:
		title = tr("Install an agent to get started")
		subtitle = tr("Install a coding agent CLI below, or connect to a remote Miya server.")
	case !fl.anyAgentSignedInOrReady():
		title = tr("Sign in to an agent")
		subtitle = tr("Sign in to an installed agent below so Miya can start conversations right away.")
	}
	fl.renderHeader(title, subtitle)

	list := ui.ScrollView().Key("fl-agents-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	list.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(4, 32, 12, 32), style.Gap(10)).Children(func() {
			if fl.isWindowsLocal() {
				fl.renderWindowsWSLRow()
			}
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(0, 2, 0, 2)).Children(func() {
				ui.Text(tr("Coding agents")).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(widgets.Muted), style.Grow(1))
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				widgets.SmallButton(tr("Check again"), updating).Key("fl-recheck").OnClick(func() {
					fl.RecheckAgents()
				})
			})
			ui.Column().Style(style.Width(style.Fill), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10), style.Overflow(style.Clip)).Children(func() {
				for i, a := range shown {
					if i > 0 {
						widgets.SettingsSeparator()
					}
					// TODO(mygo 1.0): renderAgentRow no longer takes a context: give the key to the element it makes with .Key
					fl.renderAgentRow(a, updates[a.ID], updating)
				}
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if hiddenCount > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
					widgets.Quiet().Key("fl-more-agents").Style(style.Height(26)).Style(style.PaddingX(10)).Children(func() {
						ui.Text(tr("Show more agents")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
					}).OnClick(func() {
						fl.showMoreAgents = true
					})
				})
			}
		})
	})
	widgets.ScrollbarsWhileScrolling(list)

	continueLabel := tr("Continue")
	if !fl.anyAgentInstalledOrInstalling() {
		continueLabel = tr("Skip for now")
	}
	fl.renderFooter(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		widgets.Quiet().Key("fl-open-remote").Label(tr("Connect to a remote server")).Children(func() {
			widgets.Icon("server", 14, widgets.Muted)
			ui.Text(tr("Connect to a remote server")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		}).OnClick(func() {
			fl.OpenRemote()
		})
	}, func() {
		ui.PrimaryButton(continueLabel).Key("fl-agents-continue").OnClick(func() {
			fl.GoToProject()
		})
	})
}

func (fl *FirstLaunch) renderWindowsWSLRow() {
	env := fl.app.C.AgentEnvironment()
	on := env.WSL != ""
	ui.Row().Key("fl-wsl").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(10, 14), style.Gap(12), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10)).Children(func() {
		widgets.SettingLabel(tr("Run agents in WSL"), tr("Switch if your agent CLIs are installed inside WSL.")).Style(style.Grow(1))
		// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
		// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Switch(widgets.ValueSignal(&on), "").Key("wsl-switch").Label(tr("Run agents in WSL")).Disabled(env.Busy).OnChange(func() {
			next := ""
			if on {
				next = "*"
			}
			fl.app.C.SetAgentEnvironment(next)
			fl.RecheckAgents()
		})
	})
}

func (fl *FirstLaunch) renderAgentRow(a agent.Availability, info cliupdate.Info, anyUpdating bool) {

	d := agentmeta.For(a.ID)
	hasSignIn := d.LoginMethod != ""
	loginUI := fl.logins[d.UsageID]
	installing := info.Updating || fl.installing[a.ID]
	installed := a.Installed()
	signedIn := false
	signedInChecked := false
	checkingSignIn := false
	if hasSignIn && loginUI != nil {
		if loginUI.Busy && loginUI.State.SessionID == "" {
			checkingSignIn = true
		}
		if loginUI.State.Identity != nil {
			signedInChecked = true
			signedIn = loginUI.State.Identity.LoggedIn
		}
	}

	ui.Column().Style(style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(54), style.Align(style.Center), style.Gap(12), style.Padding(10, 14)).Children(func() {
			ui.Box().Style(style.Width(32), style.Height(32), style.NoShrink(true), style.Radius(8), style.Background(widgets.Bubble), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				widgets.AgentIcon(a.ID, 18)
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(a.Name).Style(style.FontSize(13), style.FontWeight(500), style.TextColor(widgets.Ink))
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case installing:
					ui.Text(tr("Installing…")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
				case !installed:
					msg := tr("Not installed")
					color := widgets.Muted
					if info.Checking {
						msg = tr("Checking…")
					} else if info.Error != "" {
						msg = info.Error
						color = widgets.Danger
					}
					ui.Text(msg).Style(style.FontSize(11), style.TextColor(color), style.MaxLines(2))
				case hasSignIn && checkingSignIn:
					ui.Text(tr("Checking sign-in status…")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
				case hasSignIn && signedIn:
					detail := tr("Signed in")
					if loginUI.State.Identity != nil && loginUI.State.Identity.Email != "" {
						detail += " · " + loginUI.State.Identity.Email
					}
					ui.Text(detail).Style(style.FontSize(11), style.TextColor(widgets.Success), style.SingleLine(true), style.Ellipsis("…"))
				case hasSignIn && signedInChecked && !signedIn:
					ui.Text(tr("Not signed in")).Style(style.FontSize(11), style.TextColor(widgets.WarnInk))
				case hasSignIn:
					ui.Text(tr("Installed")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
				default:
					ui.Text(tr("Installed")).Style(style.FontSize(11), style.TextColor(widgets.Success))
				}
			})

			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case installing:
				ui.Spinner().Style(style.FontSize(13))
			case !installed:
				canInstall := info.Install && info.Command != "" && !info.Checking
				if canInstall {
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					widgets.SmallButton(tr("Install"), anyUpdating).Key("install").Label(fmt.Sprintf(tr("Install %s"), a.Name)).OnClick(func() {
						fl.InstallAgent(a.ID)
					})
				} else if info.Checking {
					ui.Spinner().Style(style.FontSize(12))
				}
			case hasSignIn && signedIn:
				widgets.Icon("check", 16, widgets.Success)
			case hasSignIn:
				if fl.loginExpanded == a.ID {
					widgets.SmallButton(tr("Cancel"), false).Key("close-signin").OnClick(func() {
						fl.CloseSignIn(a.ID)
					})
				} else {
					widgets.SmallButton(tr("Sign in"), checkingSignIn).Key("signin").Label(fmt.Sprintf(tr("Sign in to %s"), a.Name)).OnClick(func() {
						fl.StartSignIn(a.ID)
					})
				}
			default:
				widgets.Icon("check", 16, widgets.Success)
			}
		})

		if installed && hasSignIn && fl.loginExpanded == a.ID && loginUI != nil {
			// TODO(mygo 1.0): renderInlineSignIn no longer takes a context: give the key to the element it makes with .Key
			fl.renderInlineSignIn(d, loginUI)
		}
	})
}

func (fl *FirstLaunch) renderInlineSignIn(provider agentmeta.Descriptor, s *AccountLoginUI) {
	c := ui.Current()
	st := s.State
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	ui.Column().Style(style.Width(style.Fill), style.Padding(10, 14, 12, 14), style.Gap(8), style.Background(widgets.Side)).Style(widgets.Reveal).Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case st.Active() && st.URL == "":
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Spinner().Style(style.FontSize(12))
				msg := tr("Generating sign-in link…")
				if provider.LoginMethod == "device" {
					msg = tr("Generating device code…")
				}
				ui.Text(msg).Style(style.FontSize(12), style.TextColor(widgets.Muted))
			})
		case st.Active() && st.URL != "":
			if provider.LoginMethod == "device" {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
					ui.Text(st.UserCode).Style(style.Font(widgets.MonoFont), style.FontSize(20), style.FontWeight(600), style.TextColor(widgets.Ink)).Selectable()
					ui.Spacer()
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					widgets.SmallButton(tr("Copy device code"), false).Key("copy-code").OnClick(func() {
						if st.UserCode != "" {
							c.WriteClipboard(st.UserCode)
						}
					})
					widgets.SmallButton(tr("Open authorization page"), false).Key("open-auth").OnClick(func() {
						fl.openExternal(st.URL)
					})
				})
				ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
					ui.Spinner().Style(style.FontSize(11))
					ui.Text(tr("Open the official authorization page and enter this device code. Sign-in completes automatically here.")).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.Grow(1), style.MinWidth(0))
				})
			} else {
				ui.Text(tr("Open the official authorization page, then paste the complete code shown there, including #state.")).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.LineHeight(1.4))
				ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
					widgets.SmallButton(tr("Open authorization page"), false).Key("open-auth").OnClick(func() {
						fl.openExternal(st.URL)
					})
					widgets.SmallButton(tr("Copy link"), false).Key("copy-link").OnClick(func() {
						c.WriteClipboard(st.URL)
					})
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.Draft in a *ui.Signal and pass it
					in := ui.TextInput(widgets.ValueSignal(&s.Draft)).Password(true).Placeholder(tr("Paste authorization code#state"))
					in.Key("auth-code").Label(fmt.Sprintf(tr("%s authorization code"), provider.Name)).Style(style.Grow(1))
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					disabled := func() bool {
						s.updates().Get()
						return s.Busy || s.State.Phase != "waiting" || strings.TrimSpace(s.Draft) == ""
					}
					submit := func() {
						if !disabled() {
							fl.loginAction(provider.UsageID, "submit")
						}
					}
					ui.Button(tr("Submit code")).Key("submit-code").Disabled(disabled).OnClick(submit)
					in.OnSubmit(submit)
				})
			}
		default:
			if msg := textutil.FirstNonEmpty(st.Error, s.Error); msg != "" {
				ui.Text(tr(msg)).Style(style.FontSize(11), style.TextColor(widgets.Danger), style.LineHeight(1.4))
			}
			ui.Row().Style(style.Gap(8)).Children(func() {
				widgets.SmallButton(tr("Try again"), s.Busy).Key("retry-signin").OnClick(func() {
					fl.loginAction(provider.UsageID, "start")
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.Active() {
			if msg := textutil.FirstNonEmpty(st.Error, s.Error); msg != "" {
				ui.Text(tr(msg)).Style(style.FontSize(11), style.TextColor(widgets.Danger), style.LineHeight(1.4))
			}
		}
	})
}

func (fl *FirstLaunch) renderRemote() {
	fl.renderHeader(tr("Connect to a remote workspace"), tr("Paste a connection code from your Miya server or another Mac."))

	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Padding(12, 32, 8, 32)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(460), style.Padding(16), style.Gap(12), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10)).Children(func() {
			ui.Field(tr("Workspace name"), func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep fl.remoteName in a *ui.Signal and pass it
				ui.TextInput(widgets.ValueSignal(&fl.remoteName)).Placeholder(tr("For example, prod-us")).Key("fl-remote-name").Label(tr("Workspace name")).Style(style.Width(style.Fill)).Disabled(fl.remoteBusy)
			})
			ui.Field(tr("Connection code"), func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep fl.remoteLink in a *ui.Signal and pass it
				in := ui.TextInput(widgets.ValueSignal(&fl.remoteLink)).Placeholder("miya://connect?…")
				in.Key("fl-remote-link").Label(tr("Connection code")).Style(style.Width(style.Fill), style.FontSize(12)).Disabled(fl.remoteBusy).AutoFocus()
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				in.OnSubmit(func() {
					if !fl.remoteBusy && strings.TrimSpace(fl.remoteLink) != "" {
						fl.ConnectRemote()
					}
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if fl.remoteBusy {
				ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Spinner().Style(style.FontSize(12))
					ui.Text(tr("Connecting…")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
				})
			} else if fl.remoteErr != "" {
				ui.Text(fl.remoteErr).Style(style.FontSize(12), style.TextColor(widgets.Danger), style.LineHeight(1.4))
			} else {
				ui.Text(tr("Run miya -connection on your server, or copy the code from Settings on another Mac.")).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.LineHeight(1.45))
			}
		})
	})

	fl.renderFooter(func() {
		ui.Button(tr("Back")).Key("fl-remote-back").OnClick(func() {
			fl.BackFromRemote()
		})
	}, func() {
		disabled := fl.remoteBusy || strings.TrimSpace(fl.remoteLink) == ""
		ui.PrimaryButton(tr("Connect")).Key("fl-remote-connect").Disabled(disabled).OnClick(func() {
			fl.ConnectRemote()
		})
	})
}

func (fl *FirstLaunch) renderProject() {

	fl.renderHeader(tr("Choose a project"), tr("Pick a folder to start working in. You can add more projects anytime."))

	list := ui.ScrollView().Key("fl-project-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	list.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(4, 32, 12, 32), style.Gap(12)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(fl.discoveredProjects) > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(0, 2, 0, 2)).Children(func() {
					ui.Text(tr("Projects")).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(widgets.Muted), style.Grow(1))
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					widgets.SmallButton(tr("Choose another folder…"), false).Key("fl-browse-another").OnClick(func() {
						fl.BrowseProjectFolder()
					})
				})
				ui.Column().Style(style.Width(style.Fill), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10), style.Overflow(style.Clip)).Children(func() {
					for i, p := range fl.discoveredProjects {
						p := p
						if i > 0 {
							widgets.SettingsSeparator()
						}
						selected := p.Path == fl.selectedProject
						// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
						row := ui.ButtonBase().Key("fl-proj:"+p.Path).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(46), style.Align(style.Center), style.Gap(10), style.Padding(8, 14), style.Cursor(style.CursorPointer)).Label(p.Name).Style(widgets.HoverColors)
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						if selected {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							row.Style(style.Background(widgets.SelectedBg))
						} else {
							row.Style(style.Hover(style.Background(widgets.Hover)))
						}
						row.Children(func() {
							widgets.Icon("folder", 17, widgets.Muted)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
								ui.Text(p.Name).Style(style.FontSize(13), style.FontWeight(500), style.TextColor(widgets.Ink), style.SingleLine(true), style.Ellipsis("…"))
								ui.Text(fl.shortenPath(p.Path)).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.Font(widgets.MonoFont), style.SingleLine(true), style.Ellipsis("…"))
							})
							if selected {
								widgets.Icon("check", 16, widgets.Accent)
							}
						})
						row.OnClick(func() {
							fl.SelectProjectPath(p.Path)
						})
					}
				})
			} else {
				ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(24, 16), style.Gap(10), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10)).Children(func() {
					widgets.Icon("folder-plus", 26, widgets.Muted)
					ui.Text(tr("Pick a project folder to get started")).Style(style.FontSize(13), style.TextColor(widgets.Ink))
					ui.Button(tr("Choose project folder…")).Key("fl-browse-empty").OnClick(func() {
						fl.BrowseProjectFolder()
					})
				})
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if fl.projectErr != "" {
				ui.Text(fl.projectErr).Style(style.FontSize(12), style.TextColor(widgets.Danger))
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if fl.phoneOptionVisible() {
				ui.Row().Key("fl-phone-opt").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(11, 14), style.Gap(14), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10)).Children(func() {
					widgets.Icon("device-mobile", 18, widgets.Muted)
					widgets.SettingLabel(tr("Enable mobile connections"), tr("Continue conversations and approve actions from Miya on your phone.")).Style(style.Grow(1))
					// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep fl.enablePhone in a *ui.Signal and pass it
					// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
					ui.Switch(widgets.ValueSignal(&fl.enablePhone), "").Key("fl-phone-switch").Label(tr("Enable mobile connections"))
				})
			}
		})
	})
	widgets.ScrollbarsWhileScrolling(list)

	fl.renderFooter(func() {
		ui.Button(tr("Back")).Key("fl-project-back").OnClick(func() {
			fl.BackToAgents()
		})
	}, func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if fl.selectedProject == "" {
			ui.Button(tr("Skip")).Key("fl-project-skip").OnClick(func() {
				fl.ContinueFromProject(false)
			})
		} else {
			ui.PrimaryButton(tr("Continue")).Key("fl-project-continue").OnClick(func() {
				fl.ContinueFromProject(true)
			})
		}
	})
}

func (fl *FirstLaunch) renderDone() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(14), style.Padding(32)).DragWindow().Children(func() {
		fl.renderBrandIcon(64, 15)
		ui.Text(tr("You are all set")).Style(style.FontSize(20), style.FontWeight(600), style.TextColor(widgets.Ink))
		ui.Text(fl.readySummary()).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.5))
		ui.Box().Style(style.Height(6))
		ui.PrimaryButton(tr("Get started")).Key("fl-start").OnClick(func() {
			fl.Finish()
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if name := fl.activeInstallName(); name != "" {
			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Padding(8, 0, 0, 0)).Children(func() {
				ui.Spinner().Style(style.FontSize(12))
				ui.Textf(tr("Installing %s in the background…"), name).Style(style.FontSize(11), style.TextColor(widgets.Muted))
			})
		}
	})
}

func (fl *FirstLaunch) renderFooter(left, right func()) {
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(widgets.Line))
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(14, 32, 18, 32), style.Gap(10)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if left != nil {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(left)
		}
		ui.Spacer()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if right != nil {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(right)
		}
	})
}
