package desktopui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	qrcode "github.com/skip2/go-qrcode"

	"miya/internal/chat/model"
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
				initialMode := 1
				if agentOnly {
					initialMode = 0
				}
				mode := ui.NewSignal(initialMode)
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
		app.remoteActivitySettings(st, act)
	})
}

func countActiveByScope(conns []svcproto.RemoteConnection, scope string) int {
	n := 0
	for _, c := range conns {
		if c.Scope == scope {
			n++
		}
	}
	return n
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
		status := tr("Agent sharing is on")
		if n := countActiveByScope(st.ActiveConnections, "agent"); n > 0 {
			status = fmt.Sprintf(tr("Agent sharing is on · %d connected"), n)
		}
		connectionStatus(true, status)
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
				wsPeers := countActiveByScope(st.ActiveConnections, "workspace")
				if wsPeers == 0 {
					wsPeers = st.Peers
				}
				if wsPeers > 0 {
					status = fmt.Sprintf(tr("%d devices connected"), wsPeers)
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

func (app *App) remoteActivitySettings(st svcproto.PhoneStatus, act func(string)) {
	// Live connected devices.
	var onlineBadge func()
	if n := len(st.ActiveConnections); n > 0 {
		onlineBadge = func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Padding(3, 9), s.Radius(999), s.Background(widgets.Success.Alpha(0.12))).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(widgets.Success), s.NoShrink(true))
				ui.Text(fmt.Sprintf(tr("%d online"), n)).Style(widgets.TabularNums, s.FontSize(widgets.TypeCaption), s.FontWeight(600), s.TextColor(widgets.Success), s.SingleLine(true))
			})
		}
	}
	ui.Column().Key("remote-active-section").Style(s.Width(s.Fill), s.Gap(10), s.Margin(8, 0, 0, 0)).Children(func() {
		widgets.SettingsHeader(tr("Connected now"), "", onlineBadge)
		widgets.SettingsCard().Style(s.Padding(0), s.Gap(0)).Children(func() {
			if len(st.ActiveConnections) == 0 {
				ui.Box().Style(s.Width(s.Fill), s.Padding(16, 20)).Children(func() {
					widgets.MutedText(tr("No external devices are connected to this computer."))
				})
				return
			}
			now := time.Now().UnixMilli()
			for i, conn := range st.ActiveConnections {
				if i > 0 {
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(widgets.Line))
				}
				app.activeConnectionRow(conn, now, act)
			}
		})
	})

	// Persisted connection history.
	var clearHistoryBtn func()
	if len(st.ConnectionHistory) > 0 {
		clearHistoryBtn = func() {
			widgets.SmallButton(tr("Clear history"), false).Key("clear-conn-history").OnClick(func() {
				app.confirmDestructive(
					tr("Clear connection history"),
					tr("Remove all past remote connection records from this computer? Active connections will stay connected."),
					tr("Clear history"),
					func() { act("clear-history") },
				)
			})
		}
	}
	ui.Column().Key("remote-history-section").Style(s.Width(s.Fill), s.Gap(10), s.Margin(8, 0, 0, 0)).Children(func() {
		widgets.SettingsHeader(tr("Connection history"), "", clearHistoryBtn)
		widgets.SettingsCard().Style(s.Padding(0), s.Gap(0)).Children(func() {
			if len(st.ConnectionHistory) == 0 {
				ui.Box().Style(s.Width(s.Fill), s.Padding(16, 20)).Children(func() {
					widgets.MutedText(tr("No past remote connections recorded yet."))
				})
				return
			}
			const initialLimit = 8
			shown := st.ConnectionHistory
			collapsed := !app.showAllConnHistory && len(shown) > initialLimit
			if collapsed {
				shown = shown[:initialLimit]
			}
			now := time.Now()
			for i, entry := range shown {
				if i > 0 {
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(widgets.Line))
				}
				app.historyConnectionRow(entry, now)
			}
			if len(st.ConnectionHistory) > initialLimit {
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(widgets.Line))
				label := fmt.Sprintf(tr("Show all (%d)"), len(st.ConnectionHistory))
				if app.showAllConnHistory {
					label = tr("Show fewer")
				}
				ui.Row().Style(s.Width(s.Fill), s.Padding(10, 20), s.Justify(s.Center)).Children(func() {
					widgets.Quiet().Key("toggle-conn-history").Label(label).Style(s.Height(28), s.Padding(0, 10), s.Radius(6), widgets.HoverColors).Children(func() {
						ui.Text(label).Style(s.FontSize(widgets.TypeMeta), s.FontWeight(500), s.TextColor(widgets.LinkInk))
					}).OnClick(func() {
						app.showAllConnHistory = !app.showAllConnHistory
						app.Bump()
					})
				})
			}
		})
	})
}

func (app *App) activeConnectionRow(conn svcproto.RemoteConnection, nowMs int64, act func(string)) {
	name := remotePeerDisplayName(conn.Name, conn.Kind, conn.OS)
	metaParts := make([]string, 0, 4)
	if actLabel := remoteActivityLabel(conn.Activity); actLabel != "" {
		metaParts = append(metaParts, actLabel)
	}
	if via := remoteTransportLabel(conn.Transport, conn.RemoteAddr); via != "" {
		metaParts = append(metaParts, via)
	}
	if conn.ConnectedAt > 0 {
		elapsed := max(int64(0), nowMs-conn.ConnectedAt)
		metaParts = append(metaParts, fmt.Sprintf(tr("Connected %s"), formatConnDuration(elapsed)))
	}
	ui.Row().Key("active-conn:"+conn.ID).Style(s.Width(s.Fill), s.Padding(13, 20), s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Width(32), s.Height(32), s.Radius(8), s.Background(widgets.Subtle), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			widgets.Icon(remotePeerIcon(conn.Name, conn.Kind, conn.OS), 17, widgets.Ink)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(widgets.Success), s.NoShrink(true))
				ui.Text(name).Style(s.FontSize(widgets.TypeUI), s.FontWeight(600), s.TextColor(widgets.Ink), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
				remoteScopeBadge(conn.Scope)
			})
			if len(metaParts) > 0 {
				ui.Text(strings.Join(metaParts, " · ")).Style(widgets.TabularNums, s.FontSize(widgets.TypeMeta), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
			}
		})
		id := conn.ID
		widgets.SmallButton(tr("Disconnect"), false).Key("disconnect-"+id).Style(s.TextColor(widgets.Danger), s.NoShrink(true)).OnClick(func() {
			act("disconnect:" + id)
			app.Bump()
		})
	})
}

func (app *App) historyConnectionRow(entry svcproto.RemoteHistoryEntry, now time.Time) {
	name := remotePeerDisplayName(entry.Name, entry.Kind, entry.OS)
	metaParts := make([]string, 0, 4)
	if len(entry.Agents) > 0 {
		names := make([]string, 0, len(entry.Agents))
		for _, id := range entry.Agents {
			if label := remoteAgentDisplayName(id); label != "" && !slices.Contains(names, label) {
				names = append(names, label)
			}
		}
		if len(names) > 0 {
			metaParts = append(metaParts, fmt.Sprintf(tr("Used %s"), strings.Join(names, ", ")))
		}
	}
	if entry.Connections == 1 {
		metaParts = append(metaParts, tr("1 connection"))
	} else if entry.Connections > 1 {
		metaParts = append(metaParts, fmt.Sprintf(tr("%d connections"), entry.Connections))
	}
	if entry.LastDurationSec > 0 {
		metaParts = append(metaParts, fmt.Sprintf(tr("Last %s"), formatConnDuration(entry.LastDurationSec*1000)))
	}
	if via := remoteTransportLabel(entry.Transport, entry.RemoteAddr); via != "" {
		metaParts = append(metaParts, via)
	}

	ui.Row().Key("hist-conn:"+entry.Key).Style(s.Width(s.Fill), s.Padding(12, 20), s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Width(32), s.Height(32), s.Radius(8), s.Background(widgets.Subtle), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			widgets.Icon(remotePeerIcon(entry.Name, entry.Kind, entry.OS), 17, widgets.Muted)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(name).Style(s.FontSize(widgets.TypeUI), s.FontWeight(500), s.TextColor(widgets.Ink), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
				remoteScopeBadge(entry.Scope)
				ui.Spacer()
				if entry.LastConnectedAt > 0 {
					ui.Text(formatConnRelativeTime(entry.LastConnectedAt, now)).Style(widgets.TabularNums, s.FontSize(widgets.TypeCaption), s.TextColor(widgets.Faint), s.SingleLine(true), s.NoShrink(true))
				}
			})
			if len(metaParts) > 0 {
				ui.Text(strings.Join(metaParts, " · ")).Style(widgets.TabularNums, s.FontSize(widgets.TypeMeta), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
			}
		})
	})
}

func remoteScopeBadge(scope string) {
	label, fg, bg := tr("Workspace"), widgets.WarnInk, widgets.WarnBg
	if scope == "agent" {
		label, fg, bg = tr("Agents only"), widgets.LinkInk, widgets.NavigationSelection
	}
	ui.Box().Style(s.Padding(2, 7), s.Radius(999), s.Background(bg), s.NoShrink(true)).Children(func() {
		ui.Text(label).Style(s.FontSize(widgets.TypeCaption), s.FontWeight(500), s.TextColor(fg), s.SingleLine(true))
	})
}

func remotePeerIcon(name, kind, osName string) string {
	if kind == "phone" || osName == "ios" || osName == "android" {
		return "device-mobile"
	}
	lower := strings.ToLower(name)
	for _, token := range []string{"macbook", "mbp", "mba", "laptop", "notebook"} {
		if strings.Contains(lower, token) {
			return "device-laptop"
		}
	}
	return "device-desktop"
}

func remotePeerDisplayName(name, kind, osName string) string {
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		return trimmed
	}
	switch {
	case kind == "phone" && osName == "ios":
		return "iPhone"
	case kind == "phone" && osName == "android":
		return "Android"
	case kind == "phone":
		return tr("Phone")
	case kind == "agent":
		return tr("Paired computer")
	default:
		return tr("Remote computer")
	}
}

func remoteAgentDisplayName(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if norm := model.NormalizeAgentID(id); norm != "" {
		return model.AgentName(norm)
	}
	return id
}

func remoteActivityLabel(activity string) string {
	activity = strings.TrimSpace(activity)
	if activity == "" {
		return ""
	}
	if activity == "remote-desktop" {
		return tr("Remote desktop active")
	}
	return fmt.Sprintf(tr("Running %s"), remoteAgentDisplayName(activity))
}

func remoteTransportLabel(transport, addr string) string {
	switch transport {
	case "lan":
		if addr != "" {
			return tr("LAN") + " · " + addr
		}
		return tr("LAN")
	case "tailcat":
		if addr != "" {
			return "Tailcat · " + addr
		}
		return "Tailcat"
	default:
		return addr
	}
}

func formatConnDuration(ms int64) string {
	sec := ms / 1000
	if sec < 60 {
		if sec <= 1 {
			return tr("just now")
		}
		return fmt.Sprintf(tr("%ds"), sec)
	}
	min := sec / 60
	if min < 60 {
		return fmt.Sprintf(tr("%dm"), min)
	}
	hr := min / 60
	remMin := min % 60
	if hr < 24 {
		if remMin == 0 {
			return fmt.Sprintf(tr("%dh"), hr)
		}
		return fmt.Sprintf(tr("%dh %dm"), hr, remMin)
	}
	days := hr / 24
	return fmt.Sprintf(tr("%dd"), days)
}

func formatConnRelativeTime(tsMs int64, now time.Time) string {
	at := time.UnixMilli(tsMs)
	diff := now.Sub(at)
	if diff < time.Minute {
		return tr("Just now")
	}
	if diff < time.Hour {
		return fmt.Sprintf(tr("%dm ago"), int(diff.Minutes()))
	}
	if diff < 24*time.Hour && at.YearDay() == now.YearDay() && at.Year() == now.Year() {
		return at.Format("15:04")
	}
	if diff < 7*24*time.Hour {
		return fmt.Sprintf(tr("%dd ago"), max(1, int(diff.Hours()/24)))
	}
	return at.Format("2006-01-02")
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
