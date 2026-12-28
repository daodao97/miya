package desktopui

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/cliupdate"
	"miya/internal/remote"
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
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(22, 32, 12, 32), style.Gap(7)).DragWindow().Children(func() {
		fl.renderBrandIcon(38, 9)
		ui.Text(title).Style(widgets.DisplayTitle(20), style.TextColor(widgets.Ink), style.TextAlign(style.Center))
		if subtitle != "" {
			ui.Text(subtitle).Style(style.FontSize(widgets.TypeUI), style.TextColor(widgets.Muted), style.TextAlign(style.Center), widgets.ProseBody(1.5))
		}
	})
}

func (fl *FirstLaunch) renderOpening() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(14), style.Padding(32)).DragWindow().Children(func() {
		fl.renderBrandIcon(68, 16)
		ui.Text("Miya").Style(widgets.DisplayTitle(22), style.TextColor(widgets.Ink))
		ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner().Style(style.FontSize(13))
			ui.Text(tr("Checking your environment…")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
		})
	})
}

func (fl *FirstLaunch) renderFailed() {
	// Keep retry and remote access reachable even for long service errors.
	scroll := ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
	scroll.Children(func() {
		ui.Column().Style(style.MinHeight(style.Fill), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(32, 48), style.Gap(12)).DragWindow().Children(func() {
			widgets.Icon("alert-circle", 36, widgets.Danger)
			ui.Text(tr("Background service did not start")).Style(widgets.DisplayTitle(20), style.TextAlign(style.Center))
			ui.Text(fl.failReason).Style(style.MaxWidth(450), style.FontSize(widgets.TypeUI), style.TextColor(widgets.Muted), style.TextAlign(style.Center), widgets.ProseBody(1.5)).Selectable()
		})
	})
	widgets.ScrollbarsWhileScrolling(scroll)
	fl.renderFooter(func() {
		fl.remoteOption("fl-failed-remote")
	}, func() {
		ui.PrimaryButton(tr("Retry")).Key("fl-retry").OnClick(func() {
			fl.Begin()
		})
	})
}

func (fl *FirstLaunch) remoteOption(key string) {
	widgets.Quiet().Key(key).Label(tr("Connect to a remote server")).Style(style.Height(30), style.Gap(6)).Children(func() {
		widgets.Icon("server", 15, widgets.LinkInk)
		ui.Text(tr("Connect to a remote server")).Style(style.FontSize(widgets.TypeMeta), style.TextColor(widgets.LinkInk))
	}).OnClick(fl.OpenRemote)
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
				widgets.SmallButton(tr("Check again"), updating).Key("fl-recheck").OnClick(func() {
					fl.RecheckAgents()
				})
			})
			ui.Column().Style(style.Width(style.Fill), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10), style.Overflow(style.Clip)).Children(func() {
				for i, a := range shown {
					if i > 0 {
						widgets.SettingsSeparator()
					}
					fl.renderAgentRow(a, updates[a.ID], updating)
				}
			})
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
		fl.remoteOption("fl-open-remote")
	}, func() {
		ui.PrimaryButton(continueLabel).Key("fl-agents-continue").OnClick(func() {
			fl.GoToProject()
		})
	})
}

func (fl *FirstLaunch) renderWindowsWSLRow() {
	env := fl.app.C.AgentEnvironment()
	on := ui.NewSignal(env.WSL != "")
	ui.Row().Key("fl-wsl").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(10, 14), style.Gap(12), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10)).Children(func() {
		widgets.SettingLabel(tr("Run agents in WSL"), tr("Switch if your agent CLIs are installed inside WSL.")).Style(style.Grow(1))
		ui.Switch(on, "").Key("wsl-switch").Label(tr("Run agents in WSL")).Disabled(env.Busy).OnChange(func() {
			next := ""
			if on.Peek() {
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
				widgets.AgentIcon(a.ID, 22)
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(a.Name).Style(style.FontSize(13), style.FontWeight(500), style.TextColor(widgets.Ink))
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

			switch {
			case installing:
				ui.Spinner().Style(style.FontSize(13))
			case !installed:
				canInstall := info.Install && info.Command != "" && !info.Checking
				if canInstall {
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
			fl.renderInlineSignIn(d, loginUI)
		}
	})
}

func (fl *FirstLaunch) renderInlineSignIn(provider agentmeta.Descriptor, s *AccountLoginUI) {
	c := ui.Current()
	st := s.State
	ui.Column().Style(style.Width(style.Fill), style.Padding(10, 14, 12, 14), style.Gap(8), style.Background(widgets.Side)).Style(widgets.Reveal).Children(func() {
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
				if provider.ID == agentmeta.Codex {
					codexDeviceAuthTip(c, fl.openExternal)
				}
			} else {
				help, placeholder := browserLoginCopy(provider)
				ui.Text(help).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.LineHeight(1.4))
				ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
					widgets.SmallButton(tr("Open authorization page"), false).Key("open-auth").OnClick(func() {
						fl.openExternal(st.URL)
					})
					widgets.SmallButton(tr("Copy link"), false).Key("copy-link").OnClick(func() {
						c.WriteClipboard(st.URL)
					})
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					in := ui.TextInput(widgets.ValueSignal(&s.Draft)).Password(true).Placeholder(placeholder)
					in.Key("auth-code").Label(fmt.Sprintf(tr("%s authorization code"), provider.Name)).Style(style.Grow(1))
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
			if provider.ID == agentmeta.Codex {
				codexDeviceAuthTip(c, fl.openExternal)
			}
			ui.Row().Style(style.Gap(8)).Children(func() {
				widgets.SmallButton(tr("Try again"), s.Busy).Key("retry-signin").OnClick(func() {
					fl.loginAction(provider.UsageID, "start")
				})
			})
		}
		if st.Active() {
			if msg := textutil.FirstNonEmpty(st.Error, s.Error); msg != "" {
				ui.Text(tr(msg)).Style(style.FontSize(11), style.TextColor(widgets.Danger), style.LineHeight(1.4))
			}
		}
	})
}

func (fl *FirstLaunch) renderRemote() {
	fl.renderHeader(tr("Connect to a remote workspace"), tr("Paste a connection code from your Miya server or another Mac."))
	code := widgets.ValueSignal(&fl.remoteLink)

	scroll := ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
	scroll.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(12, 32, 16, 32)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.MaxWidth(424), style.Gap(16)).Children(func() {
				ui.Field(tr("Workspace name"), func() {
					ui.TextInput(widgets.ValueSignal(&fl.remoteName)).Placeholder(tr("For example, prod-us")).Key("fl-remote-name").Label(tr("Workspace name")).Style(style.Width(style.Fill)).Disabled(fl.remoteBusy)
				})
				ui.Field(tr("Connection code"), func() {
					in := ui.TextInput(code).Placeholder("miya://connect?…")
					in.Key("fl-remote-link").Label(tr("Connection code")).Style(style.Width(style.Fill), style.FontSize(12)).Disabled(fl.remoteBusy).AutoFocus()
					in.OnSubmit(func() {
						if !fl.remoteBusy && strings.TrimSpace(fl.remoteLink) != "" {
							fl.ConnectRemote()
						}
					})
				})
				if fl.remoteBusy {
					ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
						ui.Spinner().Style(style.FontSize(12))
						ui.Text(tr("Connecting…")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
					})
				} else if fl.remoteErr != "" {
					ui.Text(fl.remoteErr).Style(style.FontSize(12), style.TextColor(widgets.Danger), style.LineHeight(1.4))
				} else {
					ui.Text(func() string {
						if remote.IsAgentOnlyLink(code.Get()) {
							return tr("This code pairs an agent computer without switching your workspace.")
						}
						return tr("Run miya -connection on your server, or copy the code from Settings on another Mac.")
					}).Style(style.FontSize(widgets.TypeMeta), style.TextColor(widgets.Muted), widgets.ProseBody(1.45))
				}
			})
		})

	})
	widgets.ScrollbarsWhileScrolling(scroll)

	fl.renderFooter(func() {
		ui.Button(tr("Back")).Key("fl-remote-back").OnClick(func() {
			fl.BackFromRemote()
		})
	}, func() {
		ui.PrimaryButton(func() string {
			if remote.IsAgentOnlyLink(code.Get()) {
				return tr("Pair computer")
			}
			return tr("Connect")
		}).Key("fl-remote-connect").Disabled(func() bool { return fl.remoteBusy || strings.TrimSpace(code.Get()) == "" }).OnClick(func() {
			fl.ConnectRemote()
		})
	})
}

func (fl *FirstLaunch) renderProject() {

	fl.renderHeader(tr("Choose a project"), tr("Pick a folder to start working in. You can add more projects anytime."))

	list := ui.ScrollView().Key("fl-project-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	list.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(4, 32, 12, 32), style.Gap(12)).Children(func() {
			if len(fl.discoveredProjects) > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(0, 2, 0, 2)).Children(func() {
					ui.Text(tr("Projects")).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(widgets.Muted), style.Grow(1))
					widgets.SmallButton(tr("Choose another folder…"), false).Key("fl-browse-another").OnClick(func() {
						fl.BrowseProjectFolder()
					})
				})
				index := ui.NewSignal(slices.IndexFunc(fl.discoveredProjects, func(p projectCandidate) bool { return p.Path == fl.selectedProject }))
				projects := ui.SegmentedBase(index)
				projects.Group.Label(tr("Projects")).Style(style.Direction(style.Vertical), style.Width(style.Fill), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10), style.Overflow(style.Clip)).Children(func() {
					for i, p := range fl.discoveredProjects {
						if i > 0 {
							widgets.SettingsSeparator()
						}
						selected := p.Path == fl.selectedProject
						row := projects.Segment().Key("fl-proj:"+p.Path).FocusRingColor(widgets.Accent).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(46), style.Align(style.Center), style.Gap(10), style.Padding(8, 14), style.Cursor(style.CursorPointer)).Label(p.Name).Description(fl.shortenPath(p.Path)).Style(widgets.HoverColors)
						if selected {
							row.Style(style.Background(widgets.NavigationSelection))
						} else {
							row.Style(style.Hover(style.Background(widgets.Hover)))
						}
						row.Children(func() {
							iconColor := widgets.Muted
							if selected {
								iconColor = widgets.LinkInk
							}
							widgets.Icon("folder", 18, iconColor)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
								ui.Text(p.Name).Style(style.FontSize(13), style.FontWeight(500), style.TextColor(widgets.Ink), style.SingleLine(true), style.Ellipsis("…"))
								ui.Text(fl.shortenPath(p.Path)).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.Font(widgets.MonoFont), style.SingleLine(true), style.Ellipsis("…"))
							})
							if selected {
								widgets.Icon("check", 16, widgets.Accent)
							}
						})
					}
				})
				projects.Group.OnChange(func() {
					fl.SelectProjectPath(fl.discoveredProjects[index.Peek()].Path)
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

			if fl.projectErr != "" {
				ui.Text(fl.projectErr).Style(style.FontSize(12), style.TextColor(widgets.Danger))
			}

			if fl.phoneOptionVisible() {
				ui.Row().Key("fl-phone-opt").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(11, 14), style.Gap(14), style.Background(widgets.Panel), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Radius(10)).Children(func() {
					widgets.Icon("device-mobile", 18, widgets.Muted)
					widgets.SettingLabel(tr("Enable mobile connections"), tr("This also enables remote workspace access. To share only agents, use Settings → Connections instead.")).Style(style.Grow(1))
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
		ui.Text(tr("You are all set")).Style(widgets.DisplayTitle(22), style.TextColor(widgets.Ink))
		ui.Text(fl.readySummary()).Style(style.FontSize(widgets.TypeUI), style.TextColor(widgets.Muted), style.TextAlign(style.Center), widgets.ProseBody(1.5))
		ui.Box().Style(style.Height(6))
		ui.PrimaryButton(tr("Get started")).Key("fl-start").OnClick(func() {
			fl.Finish()
		})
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
		if left != nil {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(left)
		}
		ui.Spacer()
		if right != nil {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(right)
		}
	})
}
