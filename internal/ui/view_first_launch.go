package desktopui

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo"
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

func (fl *FirstLaunch) Render(c *ui.Context) {
	widgets.UseInterfaceLanguage(c)
	fl.app.ApplyAppearance()
	c.SetTheme(fl.app.Theme)
	fl.syncAgentTransitions()

	ui.Column(c).Fill().Background(widgets.Canvas).TextColor(widgets.Ink).FontSize(13).Children(func() {
		ui.Column(c.Key(fmt.Sprint("fl-step:", fl.step))).Fill().Transition(widgets.CrossFade).Children(func() {
			switch fl.step {
			case flOpening:
				fl.renderOpening(c)
			case flFailed:
				fl.renderFailed(c)
			case flAgents:
				fl.renderAgents(c)
			case flRemote:
				fl.renderRemote(c)
			case flProject:
				fl.renderProject(c)
			case flDone:
				fl.renderDone(c)
			}
		})
	})
}

func (fl *FirstLaunch) renderBrandIcon(c *ui.Context, size, radius float32) {
	if img := miyaBrandIcon(); img != nil {
		ui.Box(c).Size(size, size).Radius(radius).Clip().Shrink(0).Children(func() {
			ui.Image(c, img).Size(size, size)
		})
		return
	}
	ui.Box(c).Size(size, size).Radius(radius).Background(widgets.Bubble).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
		ui.Text(c, "M").FontSize(size * 0.5).FontWeight(700).TextColor(widgets.Ink)
	})
}

func (fl *FirstLaunch) renderHeader(c *ui.Context, title, subtitle string) {
	ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(26, 32, 12, 32).Gap(8).DragWindow().Children(func() {
		fl.renderBrandIcon(c, 34, 8)
		ui.Text(c, title).FontSize(18).FontWeight(600).TextColor(widgets.Ink)
		if subtitle != "" {
			ui.Text(c, subtitle).FontSize(12).TextColor(widgets.Muted).LineHeight(1.45)
		}
	})
}

func (fl *FirstLaunch) renderOpening(c *ui.Context) {
	ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(14).Padding(32).DragWindow().Children(func() {
		fl.renderBrandIcon(c, 68, 16)
		ui.Text(c, "Miya").FontSize(22).FontWeight(600).TextColor(widgets.Ink)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Spinner(c).FontSize(13)
			ui.Text(c, tr("Checking your environment…")).FontSize(12).TextColor(widgets.Muted)
		})
	})
}

func (fl *FirstLaunch) renderFailed(c *ui.Context) {
	fl.renderHeader(c, tr("Background service did not start"), "")
	ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Padding(0, 48).Gap(10).Children(func() {
		widgets.Icon(c, "alert-circle", 28, widgets.Danger)
		ui.Text(c, fl.failReason).FontSize(12).TextColor(widgets.Muted).LineHeight(1.5)
	})
	fl.renderFooter(c, func() {
		if widgets.Quiet(c.Key("fl-failed-remote")).Label(tr("Connect to a remote server")).Children(func() {
			widgets.Icon(c, "server", 14, widgets.Muted)
			ui.Text(c, tr("Connect to a remote server")).FontSize(12).TextColor(widgets.Muted)
		}).Clicked() {
			fl.OpenRemote()
		}
	}, func() {
		if ui.PrimaryButton(c.Key("fl-retry"), tr("Retry")).Clicked() {
			fl.Begin()
		}
	})
}

func (fl *FirstLaunch) renderAgents(c *ui.Context) {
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
	fl.renderHeader(c, title, subtitle)

	list := ui.Scroll(c.Key("fl-agents-scroll")).Grow(1).MinHeight(0).FillWidth()
	list.Children(func() {
		ui.Column(c).FillWidth().Padding(4, 32, 12, 32).Gap(10).Children(func() {
			if fl.isWindowsLocal() {
				fl.renderWindowsWSLRow(c)
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).PaddingX(2).Children(func() {
				ui.Text(c, tr("Coding agents")).FontSize(12).FontWeight(600).TextColor(widgets.Muted).Grow(1)
				if widgets.SmallButton(c.Key("fl-recheck"), tr("Check again"), updating).Clicked() {
					fl.RecheckAgents()
				}
			})
			ui.Column(c).FillWidth().Background(widgets.Panel).Border(1, widgets.Line).Radius(10).Clip().Children(func() {
				for i, a := range shown {
					if i > 0 {
						widgets.SettingsSeparator(c.Key(fmt.Sprint("sep-", i)))
					}
					fl.renderAgentRow(c.Key("fl-agent:"+a.ID), a, updates[a.ID], updating)
				}
			})
			if hiddenCount > 0 {
				ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
					if widgets.Quiet(c.Key("fl-more-agents")).Height(26).PaddingX(10).Children(func() {
						ui.Text(c, tr("Show more agents")).FontSize(11).TextColor(widgets.Muted)
					}).Clicked() {
						fl.showMoreAgents = true
					}
				})
			}
		})
	})
	widgets.ScrollbarsWhileScrolling(c, list)

	continueLabel := tr("Continue")
	if !fl.anyAgentInstalledOrInstalling() {
		continueLabel = tr("Skip for now")
	}
	fl.renderFooter(c, func() {
		if widgets.Quiet(c.Key("fl-open-remote")).Label(tr("Connect to a remote server")).Children(func() {
			widgets.Icon(c, "server", 14, widgets.Muted)
			ui.Text(c, tr("Connect to a remote server")).FontSize(12).TextColor(widgets.Muted)
		}).Clicked() {
			fl.OpenRemote()
		}
	}, func() {
		if ui.PrimaryButton(c.Key("fl-agents-continue"), continueLabel).Clicked() {
			fl.GoToProject()
		}
	})
}

func (fl *FirstLaunch) renderWindowsWSLRow(c *ui.Context) {
	env := fl.app.C.AgentEnvironment()
	on := env.WSL != ""
	ui.Row(c.Key("fl-wsl")).FillWidth().AlignItems(ui.Center).Padding(10, 14).Gap(12).Background(widgets.Panel).Border(1, widgets.Line).Radius(10).Children(func() {
		widgets.SettingLabel(c, tr("Run agents in WSL"), tr("Switch if your agent CLIs are installed inside WSL.")).Grow(1)
		if ui.Switch(c.Key("wsl-switch"), &on).Label(tr("Run agents in WSL")).Disabled(env.Busy).Changed() {
			next := ""
			if on {
				next = "*"
			}
			fl.app.C.SetAgentEnvironment(next)
			fl.RecheckAgents()
		}
	})
}

func (fl *FirstLaunch) renderAgentRow(c *ui.Context, a agent.Availability, info cliupdate.Info, anyUpdating bool) {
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

	ui.Column(c).FillWidth().Children(func() {
		ui.Row(c).FillWidth().MinWidth(0).MinHeight(54).AlignItems(ui.Center).Gap(12).Padding(10, 14).Children(func() {
			ui.Box(c).Size(32, 32).Shrink(0).Radius(8).Background(widgets.Bubble).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				widgets.AgentIcon(c, a.ID, 18)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, a.Name).FontSize(13).FontWeight(500).TextColor(widgets.Ink)
				switch {
				case installing:
					ui.Text(c, tr("Installing…")).FontSize(11).TextColor(widgets.Muted)
				case !installed:
					msg := tr("Not installed")
					color := widgets.Muted
					if info.Checking {
						msg = tr("Checking…")
					} else if info.Error != "" {
						msg = info.Error
						color = widgets.Danger
					}
					ui.Text(c, msg).FontSize(11).TextColor(color).MaxLines(2)
				case hasSignIn && checkingSignIn:
					ui.Text(c, tr("Checking sign-in status…")).FontSize(11).TextColor(widgets.Muted)
				case hasSignIn && signedIn:
					detail := tr("Signed in")
					if loginUI.State.Identity != nil && loginUI.State.Identity.Email != "" {
						detail += " · " + loginUI.State.Identity.Email
					}
					ui.Text(c, detail).FontSize(11).TextColor(widgets.Success).SingleLine().Ellipsis("…")
				case hasSignIn && signedInChecked && !signedIn:
					ui.Text(c, tr("Not signed in")).FontSize(11).TextColor(widgets.WarnInk)
				case hasSignIn:
					ui.Text(c, tr("Installed")).FontSize(11).TextColor(widgets.Muted)
				default:
					ui.Text(c, tr("Installed")).FontSize(11).TextColor(widgets.Success)
				}
			})

			switch {
			case installing:
				ui.Spinner(c).FontSize(13)
			case !installed:
				canInstall := info.Install && info.Command != "" && !info.Checking
				if canInstall {
					if widgets.SmallButton(c.Key("install"), tr("Install"), anyUpdating).Label(fmt.Sprintf(tr("Install %s"), a.Name)).Clicked() {
						fl.InstallAgent(a.ID)
					}
				} else if info.Checking {
					ui.Spinner(c).FontSize(12)
				}
			case hasSignIn && signedIn:
				widgets.Icon(c, "check", 16, widgets.Success)
			case hasSignIn:
				if fl.loginExpanded == a.ID {
					if widgets.SmallButton(c.Key("close-signin"), tr("Cancel"), false).Clicked() {
						fl.CloseSignIn(a.ID)
					}
				} else {
					if widgets.SmallButton(c.Key("signin"), tr("Sign in"), checkingSignIn).Label(fmt.Sprintf(tr("Sign in to %s"), a.Name)).Clicked() {
						fl.StartSignIn(a.ID)
					}
				}
			default:
				widgets.Icon(c, "check", 16, widgets.Success)
			}
		})

		if installed && hasSignIn && fl.loginExpanded == a.ID && loginUI != nil {
			fl.renderInlineSignIn(c.Key("signin-panel:"+a.ID), d, loginUI)
		}
	})
}

func (fl *FirstLaunch) renderInlineSignIn(c *ui.Context, provider agentmeta.Descriptor, s *AccountLoginUI) {
	st := s.State
	ui.Column(c).FillWidth().Padding(10, 14, 12, 14).Gap(8).Background(widgets.Side).Transition(widgets.Reveal).Children(func() {
		switch {
		case st.Active() && st.URL == "":
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Spinner(c).FontSize(12)
				msg := tr("Generating sign-in link…")
				if provider.LoginMethod == "device" {
					msg = tr("Generating device code…")
				}
				ui.Text(c, msg).FontSize(12).TextColor(widgets.Muted)
			})
		case st.Active() && st.URL != "":
			if provider.LoginMethod == "device" {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Text(c, st.UserCode).Font(widgets.MonoFont).FontSize(20).FontWeight(600).TextColor(widgets.Ink).Selectable()
					ui.Spacer(c)
					if st.UserCode != "" && widgets.SmallButton(c.Key("copy-code"), tr("Copy device code"), false).Clicked() {
						c.WriteClipboard(st.UserCode)
					}
					if widgets.SmallButton(c.Key("open-auth"), tr("Open authorization page"), false).Clicked() {
						fl.openExternal(st.URL)
					}
				})
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Spinner(c).FontSize(11)
					ui.Text(c, tr("Open the official authorization page and enter this device code. Sign-in completes automatically here.")).FontSize(11).TextColor(widgets.Muted).Grow(1).MinWidth(0)
				})
			} else {
				ui.Text(c, tr("Open the official authorization page, then paste the complete code shown there, including #state.")).FontSize(11).TextColor(widgets.Muted).LineHeight(1.4)
				ui.Row(c).Wrap().Gap(8).Children(func() {
					if widgets.SmallButton(c.Key("open-auth"), tr("Open authorization page"), false).Clicked() {
						fl.openExternal(st.URL)
					}
					if widgets.SmallButton(c.Key("copy-link"), tr("Copy link"), false).Clicked() {
						c.WriteClipboard(st.URL)
					}
				})
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					in := ui.TextInput(c.Key("auth-code"), &s.Draft).Password().Label(fmt.Sprintf(tr("%s authorization code"), provider.Name)).Placeholder(tr("Paste authorization code#state")).Grow(1)
					submitted := in.Submitted()
					disabled := s.Busy || st.Phase != "waiting" || strings.TrimSpace(s.Draft) == ""
					clicked := ui.Button(c.Key("submit-code"), tr("Submit code")).Disabled(disabled).Clicked()
					if (submitted || clicked) && !disabled {
						fl.loginAction(provider.UsageID, "submit")
					}
				})
			}
		default:
			if msg := textutil.FirstNonEmpty(st.Error, s.Error); msg != "" {
				ui.Text(c, tr(msg)).FontSize(11).TextColor(widgets.Danger).LineHeight(1.4)
			}
			ui.Row(c).Gap(8).Children(func() {
				if widgets.SmallButton(c.Key("retry-signin"), tr("Try again"), s.Busy).Clicked() {
					fl.loginAction(provider.UsageID, "start")
				}
			})
		}
		if st.Active() {
			if msg := textutil.FirstNonEmpty(st.Error, s.Error); msg != "" {
				ui.Text(c, tr(msg)).FontSize(11).TextColor(widgets.Danger).LineHeight(1.4)
			}
		}
	})
}

func (fl *FirstLaunch) renderRemote(c *ui.Context) {
	fl.renderHeader(c, tr("Connect to a remote workspace"), tr("Paste a connection code from your Miya server or another Mac."))

	ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Padding(12, 32, 8, 32).Children(func() {
		ui.Column(c).FillWidth().MaxWidth(460).Padding(16).Gap(12).Background(widgets.Panel).Border(1, widgets.Line).Radius(10).Children(func() {
			ui.Field(c, tr("Workspace name"), func() {
				ui.TextInput(c.Key("fl-remote-name"), &fl.remoteName).Placeholder(tr("For example, prod-us")).Label(tr("Workspace name")).FillWidth().Disabled(fl.remoteBusy)
			})
			ui.Field(c, tr("Connection code"), func() {
				in := ui.TextInput(c.Key("fl-remote-link"), &fl.remoteLink).Placeholder("miya://connect?…").Label(tr("Connection code")).FillWidth().FontSize(12).Disabled(fl.remoteBusy).AutoFocus()
				if in.Submitted() && !fl.remoteBusy && strings.TrimSpace(fl.remoteLink) != "" {
					fl.ConnectRemote()
				}
			})
			if fl.remoteBusy {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Spinner(c).FontSize(12)
					ui.Text(c, tr("Connecting…")).FontSize(12).TextColor(widgets.Muted)
				})
			} else if fl.remoteErr != "" {
				ui.Text(c, fl.remoteErr).FontSize(12).TextColor(widgets.Danger).LineHeight(1.4)
			} else {
				ui.Text(c, tr("Run miya -connection on your server, or copy the code from Settings on another Mac.")).FontSize(11).TextColor(widgets.Muted).LineHeight(1.45)
			}
		})
	})

	fl.renderFooter(c, func() {
		if ui.Button(c.Key("fl-remote-back"), tr("Back")).Clicked() {
			fl.BackFromRemote()
		}
	}, func() {
		disabled := fl.remoteBusy || strings.TrimSpace(fl.remoteLink) == ""
		if ui.PrimaryButton(c.Key("fl-remote-connect"), tr("Connect")).Disabled(disabled).Clicked() {
			fl.ConnectRemote()
		}
	})
}

func (fl *FirstLaunch) renderProject(c *ui.Context) {
	fl.renderHeader(c, tr("Choose a project"), tr("Pick a folder to start working in. You can add more projects anytime."))

	list := ui.Scroll(c.Key("fl-project-scroll")).Grow(1).MinHeight(0).FillWidth()
	list.Children(func() {
		ui.Column(c).FillWidth().Padding(4, 32, 12, 32).Gap(12).Children(func() {
			if len(fl.discoveredProjects) > 0 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).PaddingX(2).Children(func() {
					ui.Text(c, tr("Projects")).FontSize(12).FontWeight(600).TextColor(widgets.Muted).Grow(1)
					if widgets.SmallButton(c.Key("fl-browse-another"), tr("Choose another folder…"), false).Clicked() {
						fl.BrowseProjectFolder()
					}
				})
				ui.Column(c).FillWidth().Background(widgets.Panel).Border(1, widgets.Line).Radius(10).Clip().Children(func() {
					for i, p := range fl.discoveredProjects {
						p := p
						if i > 0 {
							widgets.SettingsSeparator(c.Key(fmt.Sprint("psep-", i)))
						}
						selected := p.Path == fl.selectedProject
						row := ui.ButtonBase(c.Key("fl-proj:"+p.Path)).Row().FillWidth().MinWidth(0).MinHeight(46).AlignItems(ui.Center).Gap(10).Padding(8, 14).Cursor(ui.CursorPointer).Label(p.Name).Transition(widgets.HoverColors)
						if selected {
							row.Background(widgets.SelectedBg)
						} else if row.Hovered() {
							row.Background(widgets.Hover)
						}
						row.Children(func() {
							widgets.Icon(c, "folder", 17, widgets.Muted)
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								ui.Text(c, p.Name).FontSize(13).FontWeight(500).TextColor(widgets.Ink).SingleLine().Ellipsis("…")
								ui.Text(c, fl.shortenPath(p.Path)).FontSize(11).TextColor(widgets.Muted).Font(widgets.MonoFont).SingleLine().Ellipsis("…")
							})
							if selected {
								widgets.Icon(c, "check", 16, widgets.Accent)
							}
						})
						if row.Clicked() {
							fl.SelectProjectPath(p.Path)
						}
					}
				})
			} else {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 16).Gap(10).Background(widgets.Panel).Border(1, widgets.Line).Radius(10).Children(func() {
					widgets.Icon(c, "folder-plus", 26, widgets.Muted)
					ui.Text(c, tr("Pick a project folder to get started")).FontSize(13).TextColor(widgets.Ink)
					if ui.Button(c.Key("fl-browse-empty"), tr("Choose project folder…")).Clicked() {
						fl.BrowseProjectFolder()
					}
				})
			}

			if fl.projectErr != "" {
				ui.Text(c, fl.projectErr).FontSize(12).TextColor(widgets.Danger)
			}

			if fl.phoneOptionVisible() {
				ui.Row(c.Key("fl-phone-opt")).FillWidth().AlignItems(ui.Center).Padding(11, 14).Gap(14).Background(widgets.Panel).Border(1, widgets.Line).Radius(10).Children(func() {
					widgets.Icon(c, "device-mobile", 18, widgets.Muted)
					widgets.SettingLabel(c, tr("Enable mobile connections"), tr("Continue conversations and approve actions from Miya on your phone.")).Grow(1)
					ui.Switch(c.Key("fl-phone-switch"), &fl.enablePhone).Label(tr("Enable mobile connections"))
				})
			}
		})
	})
	widgets.ScrollbarsWhileScrolling(c, list)

	fl.renderFooter(c, func() {
		if ui.Button(c.Key("fl-project-back"), tr("Back")).Clicked() {
			fl.BackToAgents()
		}
	}, func() {
		if fl.selectedProject == "" {
			if ui.Button(c.Key("fl-project-skip"), tr("Skip")).Clicked() {
				fl.ContinueFromProject(false)
			}
		} else {
			if ui.PrimaryButton(c.Key("fl-project-continue"), tr("Continue")).Clicked() {
				fl.ContinueFromProject(true)
			}
		}
	})
}

func (fl *FirstLaunch) renderDone(c *ui.Context) {
	ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(14).Padding(32).DragWindow().Children(func() {
		fl.renderBrandIcon(c, 64, 15)
		ui.Text(c, tr("You are all set")).FontSize(20).FontWeight(600).TextColor(widgets.Ink)
		ui.Text(c, fl.readySummary()).FontSize(12).TextColor(widgets.Muted).LineHeight(1.5)
		ui.Box(c).Height(6)
		if ui.PrimaryButton(c.Key("fl-start"), tr("Get started")).Clicked() {
			fl.Finish()
		}
		if name := fl.activeInstallName(); name != "" {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(8, 0, 0, 0).Children(func() {
				ui.Spinner(c).FontSize(12)
				ui.Text(c, fmt.Sprintf(tr("Installing %s in the background…"), name)).FontSize(11).TextColor(widgets.Muted)
			})
		}
	})
}

func (fl *FirstLaunch) renderFooter(c *ui.Context, left, right func()) {
	ui.Box(c).FillWidth().Height(1).Background(widgets.Line)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(14, 32, 18, 32).Gap(10).Children(func() {
		if left != nil {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(left)
		}
		ui.Spacer(c)
		if right != nil {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(right)
		}
	})
}
