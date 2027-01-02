package desktopui

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (p *peerDesktop) view() {
	c := ui.Current()
	widgets.UseInterfaceLanguage()
	if p.app != nil {
		p.app.bindWindowTheme(c)
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(widgets.Canvas), s.TextColor(widgets.Ink), s.FontSize(13)).Children(func() {
		p.toolbar()
		type bodyKey struct {
			picker string
			live   bool
			busy   bool
		}
		ui.DynamicOn(func() bodyKey {
			p.revSignal().Get()
			if p.picker != "" {
				return bodyKey{picker: p.picker}
			}
			if p.live {
				return bodyKey{live: true}
			}
			return bodyKey{busy: p.busy}
		}, func(k bodyKey) {
			switch {
			case k.picker != "":
				p.targetPicker()
			case k.live:
				p.screen()
			default:
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
					if k.busy {
						ui.Spinner()
					} else {
						ui.Button(tr("Reconnect")).Key("reconnect").OnClick(p.connect)
					}
				})
			}
		})
		ui.Show(func() bool {
			p.revSignal().Get()
			return p.locked && p.picker == "" && p.live
		}, p.unlockBar)
		ui.Show(func() bool {
			p.revSignal().Get()
			return p.status != "" || p.frameError != ""
		}, func() {
			ui.Text(func() string {
				p.revSignal().Get()
				return textutil.FirstNonEmpty(p.status, p.frameError)
			}).Style(s.Width(s.Fill), s.Padding(8, 14), s.TextColor(widgets.Muted), s.MaxLines(3))
		})
	})
}

func (p *peerDesktop) toolbar() {
	isBusy := func() bool {
		p.revSignal().Get()
		return p.busy
	}
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.Gap(6), s.Align(s.Center), s.Background(widgets.Panel)).Children(func() {
		ui.Text(func() string {
			p.revSignal().Get()
			return textutil.FirstNonEmpty(p.target, p.name)
		}).Style(s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(600))
		ui.Show(func() bool {
			p.revSignal().Get()
			return p.client != nil && p.session.Pick
		}, func() {
			ui.Button(tr("Full desktop")).Key("desktop-target").Disabled(isBusy).OnClick(func() {
				if p.session.Displays {
					p.pick("displays")
				} else {
					p.selectTarget(desktop.Display{}, desktop.Window{})
				}
			})
			ui.Button(tr("Windows")).Key("desktop-windows").Disabled(isBusy).OnClick(func() {
				p.pick("windows")
			})
			ui.Show(func() bool {
				p.revSignal().Get()
				return p.session.Apps
			}, func() {
				ui.Button(tr("Apps")).Key("desktop-apps").Disabled(isBusy).OnClick(func() {
					p.pick("apps")
				})
			})
		})
		ui.Show(func() bool {
			p.revSignal().Get()
			return p.client != nil && p.session.Privacy
		}, func() {
			ui.Button(tr("Privacy mode")).Key("desktop-privacy").Disabled(func() bool {
				p.revSignal().Get()
				return p.busy || !p.privacy && (p.image == nil || p.locked)
			}).Style(s.Dynamic(func() s.Attr {
				p.revSignal().Get()
				if p.privacy {
					return s.Background(widgets.Hover)
				}
				return s.Of()
			})).OnClick(func() {
				p.togglePrivacy()
			})
		})
		ui.Button(tr("Close")).Key("close-desktop").OnClick(func() {
			if p.window != nil {
				p.window.Close()
			}
		})
	})
}

func (p *peerDesktop) screen() {
	vp := ui.Column().Key("peer-screen").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip), s.Background(s.RGB(0, 0, 0))).
		Label(tr("Remote desktop")).Focusable().Ref(&p.focus).TextClient(p)
	widgets.BindViewportInput(vp, p.handleInput)
	if bounds := vp.Bounds(); bounds.W > 0 && bounds.H > 0 {
		p.viewport = bounds
	}
	ui.Watch(vp.Size().Get, func(size, _ ui.Size) {
		if size.Width > 0 && size.Height > 0 {
			next := ui.Rect{W: size.Width, H: size.Height}
			if next != p.viewport {
				p.viewport = next
				if p.zoom > 1 {
					p.bumpViewport()
				}
			}
		}
	})
	vp.DrawOver(func(_ *ui.Painter, box ui.Rect) { p.viewport = box })
	vp.Children(func() {
		type screenKey struct {
			hasImage bool
			zoomed   bool
			locked   bool
		}
		ui.DynamicOn(func() screenKey {
			p.revSignal().Get()
			p.viewportRevSignal().Get()
			if p.image != nil {
				return screenKey{hasImage: true, zoomed: p.zoom > 1}
			}
			return screenKey{locked: p.locked}
		}, func(k screenKey) {
			if k.hasImage {
				src := func() ui.ImageSource {
					p.revSignal().Get()
					return p.image
				}
				if k.zoomed {
					ui.Image(src).Fit(ui.FillBox).Style(s.Position(s.Absolute), s.Dynamic(func() s.Attr {
						p.revSignal().Get()
						p.viewportRevSignal().Get()
						r := p.imageRect()
						return s.Of(s.Left(r.X), s.Top(r.Y), s.Width(r.W), s.Height(r.H))
					}))
				} else {
					ui.Image(src).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.MinWidth(0))
				}
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
				if k.locked {
					ui.Text(tr("Mac is locked")).Style(s.TextColor(s.RGB(255, 255, 255)))
				} else {
					ui.Spinner()
					ui.Text(tr("Loading screen…")).Style(s.TextColor(s.RGB(255, 255, 255)))
				}
			})
		})
	})
}

func (p *peerDesktop) unlockBar() {
	password := p.passwordSignal()
	onActivate := func() {
		if !p.busy && control.ValidUnlockPassword(password.Peek()) {
			p.unlock()
		}
	}
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
		input := ui.TextInput(password).Password(true).Placeholder(tr("Mac login password"))
		input.Key("unlock-password").Style(s.Grow(1)).Label(tr("Mac login password")).Disabled(func() bool {
			p.revSignal().Get()
			return p.busy
		})
		ui.Button(tr("Unlock")).Key("unlock-mac").Disabled(func() bool {
			p.revSignal().Get()
			return p.busy || !control.ValidUnlockPassword(password.Get())
		}).OnClick(onActivate)
		input.OnSubmit(onActivate)
	})
}

func (p *peerDesktop) targetPicker() {
	isBusy := func() bool {
		p.revSignal().Get()
		return p.busy
	}
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(12, 16), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool {
				p.revSignal().Get()
				return p.live
			}, func() {
				ui.Button(tr("Back")).Key("picker-back").Disabled(isBusy).OnClick(func() {
					if p.live {
						p.picker, p.status, p.frameBackoff = "", "", time.Time{}
						p.bump()
						p.poll()
					}
				})
			})
			ui.Button(tr("Refresh")).Key("picker-refresh").Disabled(func() bool {
				p.revSignal().Get()
				return p.busy || p.picker == ""
			}).OnClick(func() {
				p.pick(p.picker)
			})
			if p.picker == "apps" {
				ui.TextInput(p.searchSignal()).Placeholder(tr("Search apps")).Key("target-search").Label(tr("Search apps")).Style(s.Grow(1))
			}
		})
		ui.ScrollView().Key("targets-"+p.picker).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Dynamic(func() {
				p.revSignal().Get()
				search := ""
				if p.picker == "apps" {
					search = p.searchSignal().Get()
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					switch p.picker {
					case "displays":
						if len(p.displays) == 0 {
							ui.Text(tr("No displays available. Wake your Mac and refresh the list."))
						}
						for i, display := range p.displays {
							d := display
							name := textutil.FirstNonEmpty(d.Name, tr("Unnamed display"))
							label := fmt.Sprintf(tr("Desktop %d"), i+1) + " · " + name
							label += fmt.Sprintf(" · %d × %d", d.Width, d.Height)
							if d.Main {
								label += " · " + tr("Main display")
							}
							ui.Button(label).Key(d.UUID).Style(s.Width(s.Fill)).Disabled(isBusy).OnClick(func() {
								p.selectTarget(d, desktop.Window{})
							})
						}
					case "windows":
						if len(p.windows) == 0 {
							ui.Text(tr("No shareable windows."))
						}
						for _, window := range p.windows {
							w := window
							key := fmt.Sprintf("%d:%d", w.ID, w.PID)
							ui.Button(peerWindowName(w)).Key(key).Style(s.Width(s.Fill)).Disabled(isBusy).OnClick(func() {
								p.selectTarget(desktop.Display{}, w)
							})
						}
					case "apps":
						for _, app := range p.apps {
							a := app
							if peerMatches(a.Name, search) || peerMatches(a.BundleID, search) {
								ui.Button(a.Name).Key(a.ID).Style(s.Width(s.Fill)).Disabled(isBusy).OnClick(func() {
									p.launch(a)
								})
							}
						}
					}
				})
			})
		})
	})
}

func peerWindowName(window desktop.Window) string {
	if window.Title == "" || window.App == "" || window.Title == window.App {
		return textutil.FirstNonEmpty(window.Title, window.App)
	}
	return window.App + " · " + window.Title
}

func peerMatches(value, search string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(strings.TrimSpace(search)))
}

// The Mac owns the actual editor. The local text client forwards committed
// text, leaving composition to the local input method.
func (p *peerDesktop) InsertText(text string, _ bool, _, _ int) {
	p.handleInput(widgets.ViewportInput{Kind: ui.InputText, Text: text})
}

func (p *peerDesktop) Compose(string, int, bool, int, int) {}
func (p *peerDesktop) EndComposition()                     {}
func (p *peerDesktop) TextInputState() ui.TextInputState {
	caret := p.focus.Bounds()
	caret.W, caret.H = 1, 16
	return ui.TextInputState{Caret: caret}
}
