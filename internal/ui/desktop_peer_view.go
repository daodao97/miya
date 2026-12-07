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
	c.SetTheme(p.app.Theme)
	p.poll()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(widgets.Canvas), s.TextColor(widgets.Ink), s.FontSize(13)).Children(func() {
		p.toolbar()
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case p.picker != "":
			p.targetPicker()
		case p.live:
			p.screen()
		default:
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if p.busy {
					ui.Spinner()
				} else {
					ui.Button(tr("Reconnect")).Key("reconnect").OnClick(p.connect)
				}
			})
		}
		if p.locked && p.picker == "" && p.live {
			p.unlockBar()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.status != "" || p.frameError != "" {
			ui.Text(textutil.FirstNonEmpty(p.status, p.frameError)).Style(s.Width(s.Fill), s.Padding(8, 14), s.TextColor(widgets.Muted), s.MaxLines(3))
		}
	})
}

func (p *peerDesktop) toolbar() {
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.Gap(6), s.Align(s.Center), s.Background(widgets.Panel)).Children(func() {
		ui.Text(textutil.FirstNonEmpty(p.target, p.name)).Style(s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"), s.FontWeight(600))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.client != nil && p.session.Pick {
			target := ui.Button(tr("Full desktop")).Key("desktop-target").Disabled(p.busy)
			target.OnClick(func() {
				if p.session.Displays {
					p.pick("displays")
				} else {
					p.selectTarget(desktop.Display{}, desktop.Window{})
				}
			})
			ui.Button(tr("Windows")).Key("desktop-windows").Disabled(p.busy).OnClick(func() {
				p.pick("windows")
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			ui.Button(tr("Apps")).Key("desktop-apps").Disabled(p.busy).OnClick(func() {
				if p.session.Apps {
					p.pick("apps")
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.client != nil && p.session.Privacy {
			button := ui.Button(tr("Privacy mode")).Key("desktop-privacy").Disabled(p.busy || !p.privacy && (p.image == nil || p.locked))
			if p.privacy {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				button.Style(s.Background(widgets.Hover))
			}
			button.OnClick(func() {
				p.togglePrivacy()
			})
		}
		ui.Button(tr("Close")).Key("close-desktop").OnClick(func() {
			p.window.Close()
		})
	})
}

func (p *peerDesktop) screen() {
	// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
	// TODO(mygo 1.0): InputMethod is gone: el.TextInputClient(client), or el.TextClient(tc)
	// TODO(mygo 1.0): TextCaret is gone: the text client reports its caret (el.TextInputClient, el.TextClient)
	vp := ui.Column().Key("peer-screen").Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip), s.Background(s.RGB(0, 0, 0))).
		Label(tr("Remote desktop")).Focusable().Ref(&p.focus).TextClient(p)
	widgets.BindViewportInput(vp, p.handleInput)
	if bounds := vp.Bounds(); bounds.W > 0 && bounds.H > 0 {
		p.viewport = bounds
	}
	vp.DrawOver(func(_ *ui.Painter, box ui.Rect) { p.viewport = box })
	vp.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.image != nil {
			if r := p.imageRect(); p.zoom > 1 && r.W > 0 && r.H > 0 {
				// TODO(mygo 1.0): .Left(r.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Top(r.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Width(r.W) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Height(r.H) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Image(func() ui.ImageSource { return p.image }).Fit(ui.FillBox).Style(s.Position(s.Absolute), s.Left(r.X), s.Top(r.Y), s.Width(r.W), s.Height(r.H))
			} else {
				ui.Image(func() ui.ImageSource { return p.image }).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.MinWidth(0))
			}
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.locked {
				ui.Text(tr("Mac is locked")).Style(s.TextColor(s.RGB(255, 255, 255)))
			} else {
				ui.Spinner()
				ui.Text(tr("Loading screen…")).Style(s.TextColor(s.RGB(255, 255, 255)))
			}
		})
	})
}

func (p *peerDesktop) unlockBar() {
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.password in a *ui.Signal and pass it
		input := ui.TextInput(widgets.ValueSignal(&p.password)).Password(true).Placeholder(tr("Mac login password"))
		input.Key("unlock-password").Style(s.Grow(1)).Label(tr("Mac login password")).Disabled(p.busy)
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		{
			onActivate := func() {
				if !p.busy && control.ValidUnlockPassword(p.password) {
					p.unlock()
				}
			}
			ui.Button(tr("Unlock")).Key("unlock-mac").Disabled(p.busy || !control.ValidUnlockPassword(p.password)).OnClick(onActivate)
			input.OnSubmit(onActivate)
		}
	})
}

func (p *peerDesktop) targetPicker() {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(12, 16), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			ui.Button(tr("Back")).Key("picker-back").Disabled(p.busy).OnClick(func() {
				if p.live {
					p.picker, p.status, p.frameBackoff = "", "", time.Time{}
				}
			})
			ui.Button(tr("Refresh")).Key("picker-refresh").Disabled(p.busy || p.picker == "").OnClick(func() {
				p.pick(p.picker)
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.picker == "apps" {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.search in a *ui.Signal and pass it
				ui.TextInput(widgets.ValueSignal(&p.search)).Placeholder(tr("Search apps")).Key("target-search").Label(tr("Search apps")).Style(s.Grow(1))
			}
		})
		ui.ScrollView().Key("targets-"+p.picker).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch p.picker {
				case "displays":
					if len(p.displays) == 0 {
						ui.Text(tr("No displays available. Wake your Mac and refresh the list."))
					}
					for i, display := range p.displays {
						name := textutil.FirstNonEmpty(display.Name, tr("Unnamed display"))
						label := fmt.Sprintf(tr("Desktop %d"), i+1) + " · " + name
						label += fmt.Sprintf(" · %d × %d", display.Width, display.Height)
						if display.Main {
							label += " · " + tr("Main display")
						}
						ui.Button(label).Key(display.UUID).Style(s.Width(s.Fill)).Disabled(p.busy).OnClick(func() {
							p.selectTarget(display, desktop.Window{})
						})
					}
				case "windows":
					if len(p.windows) == 0 {
						ui.Text(tr("No shareable windows."))
					}
					for _, window := range p.windows {
						key := fmt.Sprintf("%d:%d", window.ID, window.PID)
						ui.Button(peerWindowName(window)).Key(key).Style(s.Width(s.Fill)).Disabled(p.busy).OnClick(func() {
							p.selectTarget(desktop.Display{}, window)
						})
					}
				case "apps":
					for _, app := range p.apps {
						if peerMatches(app.Name, p.search) || peerMatches(app.BundleID, p.search) {
							ui.Button(app.Name).Key(app.ID).Style(s.Width(s.Fill)).Disabled(p.busy).OnClick(func() {
								p.launch(app)
							})
						}
					}
				}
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
