package desktopui

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	qrcode "github.com/skip2/go-qrcode"

	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
	"miya/internal/widgets"
)

// The selected tab only chooses which independent grant to display. It never
// enables the broader grant or reuses its code when agent sharing is off.
func (app *App) phoneSettings() {
	st, act, ok := app.C.PhoneControls()
	ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
		widgets.SettingsHeader(tr("Remote connections"), "", nil)
		if !ok {
			widgets.SettingsCard().Style(s.Padding(20)).Children(func() {
				widgets.MutedText(tr("Miya background service is not running. Open Miya first."))
			})
			return
		}
		if st.AgentSharingSupported && app.sharingScope == "" {
			app.sharingScope = "agent"
			if (st.Enabled || st.Link != "") && !st.AgentEnabled && st.AgentLink == "" {
				app.sharingScope = "workspace"
			}
		}
		agentOnly := st.AgentSharingSupported && app.sharingScope == "agent"
		widgets.SettingsCard().Style(s.Padding(20), s.Gap(14)).Children(func() {
			if st.AgentSharingSupported {
				mode := ui.NewSignal(1)
				if agentOnly {
					mode.Set(0)
				}
				ui.Segmented(mode, tr("Share agents only"), tr("Allow remote workspace")).FillEqually().Key("connection-scope").Label(tr("Connection permissions")).OnChange(func() {
					app.sharingScope = "agent"
					if mode.Peek() == 1 {
						app.sharingScope = "workspace"
					}
					app.Bump()
				})
			} else {
				widgets.MutedText(tr("Update the Miya background service to generate an agent-only code."))
			}
			if agentOnly {
				app.agentShareSettings(st, act)
			} else {
				app.workspaceShareSettings(st, act)
			}
		})
	})
}

func (app *App) agentShareSettings(st svcproto.PhoneStatus, act func(string)) {
	widgets.SettingLabel(tr("Use this computer’s agents"), tr("Another computer can use your signed-in agents and quota on its own projects. This code does not grant access to your files, chats, terminal or screen."))
	if st.Enabled || st.Link != "" {
		ui.Text(tr("Workspace sharing is also on. Reset its code to revoke existing workspace access.")).Style(s.TextColor(widgets.Muted), s.FontSize(12), s.LineHeight(1.5))
	}
	switch {
	case st.AgentBusy:
		sharingProgress()
	case st.AgentLink == "":
		ui.PrimaryButton(tr("Generate agent code")).Key("agent-share-start").Style(s.AlignSelf(s.Start)).OnClick(func() { act("agent-start"); app.Bump() })
	case !remote.IsAgentOnlyLink(st.AgentLink):
		sharingError(tr("Invalid connection code"))
	default:
		connectionStatus(true, tr("Agent sharing is on"))
		widgets.MutedText(tr("On the other computer, open Paired computers → Add computer and paste this code."))
		app.sharingActions(st.AgentLink, true, act)
	}
	if st.AgentEnabled && st.AgentLink == "" {
		widgets.SmallButton(tr("Stop sharing"), false).Key("agent-share-stop").Style(s.AlignSelf(s.Start), s.TextColor(widgets.Danger)).OnClick(func() { act("agent-stop"); app.Bump() })
	}
	sharingError(st.AgentMessage)
}

func (app *App) workspaceShareSettings(st svcproto.PhoneStatus, act func(string)) {
	access := tr("This code grants access to your projects, chats, files, terminal, remote desktop and signed-in agents. Share it only with trusted devices.")
	if app.C.RemoteHost() {
		access = tr("The server connection code lets desktop clients act as the server account. Share only with trusted devices. Resetting requires all devices to reconnect.")
	}
	widgets.SettingLabel(tr("Workspace and mobile access"), access)
	switch {
	case st.Busy:
		sharingProgress()
	case st.Link == "":
		ui.PrimaryButton(tr("Generate workspace code")).Key("phone-start").Style(s.AlignSelf(s.Start)).OnClick(func() { act("start"); app.Bump() })
	default:
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(20)).Children(func() {
			if qr := phoneQR(st.Link); len(qr) > 0 {
				// A QR code reads on white in either theme.
				ui.Box().Key("phone-qr-frame").Style(s.NoShrink(true), s.Padding(10), s.Background(s.Hex("#ffffff")), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(12)).Children(func() {
					ui.Box().Key("phone-qr").Label(tr("Mobile connection QR code")).Style(s.Width(200), s.Height(200), s.Background(s.Hex("#ffffff"))).Draw(func(painter *ui.Painter, r ui.Rect) { paintQR(painter, r, qr) })
				})
			}
			ui.Column().Style(s.Grow(1), s.Basis(240), s.MinWidth(0), s.Gap(14)).Children(func() {
				status := tr("Workspace sharing is on")
				if st.Peers > 0 {
					status = fmt.Sprintf(tr("%d phones connected"), st.Peers)
				}
				connectionStatus(true, status)
				widgets.MutedText(tr("Scan with Miya on your phone, or copy the code to another computer. Resetting requires all devices using this code to pair again."))
				app.sharingActions(st.Link, false, act)
			})
		})
	}
	if st.Enabled && st.Link == "" {
		widgets.SmallButton(tr("Stop sharing"), false).Key("phone-stop").Style(s.AlignSelf(s.Start), s.TextColor(widgets.Danger)).OnClick(func() { act("stop"); app.Bump() })
	}
	sharingError(st.Message)
}

func sharingProgress() {
	ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() { ui.Spinner(); widgets.MutedText(tr("Generating connection code…")) })
}

func sharingError(message string) {
	if message != "" {
		ui.Text(message).Style(s.TextColor(widgets.Danger), s.FontSize(12))
	}
}

func connectionStatus(ready bool, label string) {
	color := widgets.Muted
	if ready {
		color = widgets.Success
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(color), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(14), s.FontWeight(500), s.TextColor(widgets.Ink), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
	})
}

func (app *App) sharingActions(link string, agentOnly bool, act func(string)) {
	c := ui.Current()
	key, prefix, copyLabel, copied := "phone-", "", tr("Copy connection code"), tr("Workspace code copied")
	if agentOnly {
		key, prefix, copyLabel, copied = "agent-share-", "agent-", tr("Copy agent code"), tr("Agent code copied")
	}
	ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
		widgets.SmallButton(copyLabel, false).Key(key + "copy").OnClick(func() { c.WriteClipboard(link); app.setNotice(copied) })
		widgets.SmallButton(tr("Reset code"), false).Key(key + "reset").Tooltip(tr("The old code will stop working for every device that uses it.")).OnClick(func() { act(prefix + "reset"); app.Bump() })
		widgets.SmallButton(tr("Stop sharing"), false).Key(key + "stop").Tooltip(tr("Disconnect now. Turning sharing back on restores this code.")).Style(s.TextColor(widgets.Danger)).OnClick(func() { act(prefix + "stop"); app.Bump() })
	})
}

// phoneQR encodes the link once, not on every frame.
var qrCache struct {
	link string
	qr   [][]bool
}

func phoneQR(link string) [][]bool {
	if link == "" {
		return nil
	}
	if qrCache.link != link {
		qrCache.link, qrCache.qr = link, nil
		if code, err := qrcode.New(link, qrcode.Medium); err == nil {
			qrCache.qr = code.Bitmap()
		}
	}
	return qrCache.qr
}

func paintQR(p *ui.Painter, r ui.Rect, code [][]bool) {
	if len(code) == 0 {
		return
	}
	p.Fill(r, s.Hex("#ffffff"), 0)
	size := float32(math.Floor(float64(min(r.W, r.H)*p.Scale()/float32(len(code))))) / p.Scale()
	x, y := r.X+(r.W-size*float32(len(code)))/2, r.Y+(r.H-size*float32(len(code)))/2
	for row, cells := range code {
		for col, on := range cells {
			if on {
				p.Fill(ui.Rect{X: x + float32(col)*size, Y: y + float32(row)*size, W: size, H: size}, s.Hex("#000000"), 0)
			}
		}
	}
}
