package mobile

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type desktopVoiceUI struct {
	State          phoneproto.DesktopVoiceState
	Sending        bool
	PendingID      string
	Hint           string
	hintSeq        int
	DismissedReply string
	DismissedError string
	ApprovalBusy   bool
	overlay        ui.Rect
}

func (m *App) desktopVoiceAvailable(p *MobileDesktopPage) bool {
	return m.State.DesktopVoice && p != nil && !p.WindowOnly && p.Client != nil
}

func (m *App) desktopVoicePage() bool {
	p := m.DesktopPage
	return m.Loaded && m.Link != "" && m.Connected &&
		m.Router().Path() == "/desktop" &&
		p != nil && !p.Floating && p.Phase == "live" && !p.Unlock.Locked &&
		m.desktopVoiceAvailable(p)
}

func (m *App) showDesktopVoiceHint(p *MobileDesktopPage, hint string) {
	if p == nil {
		return
	}
	p.Voice.hintSeq++
	seq := p.Voice.hintSeq
	p.Voice.Hint = hint
	m.desktopAfter(p, 3*time.Second, func() {
		if p.Voice.hintSeq == seq {
			p.Voice.Hint = ""
		}
	})
}

func (m *App) SendDesktopVoice(p *MobileDesktopPage, text string) {
	text = strings.TrimSpace(text)
	if p == nil || p.Client == nil || p.Conn == nil || text == "" || p.Phase != "live" || !m.Connected {
		return
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return
	}
	id := hex.EncodeToString(raw[:])
	token := p.Client.Token()
	p.Voice.Sending = true
	p.Voice.PendingID = id
	p.Voice.Hint = ""
	p.Voice.DismissedReply = ""
	p.Voice.DismissedError = ""
	p.Voice.State.Token = token
	p.Voice.State.Prompt = text
	p.Voice.State.Error = ""
	p.Voice.State.Reply = ""
	p.Voice.State.Stopping = false
	m.Refresh()

	conn, gen := p.Conn, p.gen
	send := m.desktopSend
	if send == nil {
		send = func(c *remote.Conn, r remote.Request) error { return c.Send(r) }
	}
	req := remote.Request{
		Op:           "desktop-voice",
		DesktopToken: token,
		RequestID:    id,
		Text:         text,
	}
	go func() {
		if err := send(conn, req); err != nil {
			m.onMain(gen, func() {
				if m.DesktopPage == p && p.Voice.PendingID == id {
					p.Voice.Sending, p.Voice.PendingID = false, ""
					p.Voice.State.Error = tr("Failed to send: ") + err.Error()
					m.Refresh()
				}
			})
		}
	}()
	m.desktopAfter(p, 20*time.Second, func() {
		if p.Voice.Sending && p.Voice.PendingID == id {
			p.Voice.Sending, p.Voice.PendingID = false, ""
			p.Voice.State.Error = tr("Desktop voice control is not responding. Try again.")
			m.Refresh()
		}
	})
}

func (m *App) StopDesktopVoice(p *MobileDesktopPage) {
	if p == nil || p.Client == nil || p.Conn == nil {
		return
	}
	if !p.Voice.Sending && !p.Voice.State.Running {
		return
	}
	token := p.Client.Token()
	p.Voice.Sending, p.Voice.PendingID = false, ""
	p.Voice.State.Stopping = true
	m.Refresh()

	conn := p.Conn
	send := m.desktopSend
	if send == nil {
		send = func(c *remote.Conn, r remote.Request) error { return c.Send(r) }
	}
	req := remote.Request{
		Op:           "desktop-voice-stop",
		DesktopToken: token,
	}
	go func() { _ = send(conn, req) }()
}

func (m *App) ReceiveDesktopVoice(conn *remote.Conn, data json.RawMessage, errMsg string) {
	var st phoneproto.DesktopVoiceState
	if len(data) > 0 && json.Unmarshal(data, &st) != nil {
		return
	}
	p := m.DesktopPage
	if p == nil || p.Conn != conn || p.Client == nil {
		return
	}
	if st.Token != "" && st.Token != p.Client.Token() {
		return
	}
	if errMsg != "" && st.Error == "" {
		st.Error = errMsg
	}
	if st.RequestID != "" && st.RequestID == p.Voice.PendingID {
		p.Voice.Sending, p.Voice.PendingID = false, ""
	} else if st.Running || st.Error != "" || st.Reply != "" || st.Approval != nil {
		p.Voice.Sending, p.Voice.PendingID = false, ""
	}
	if st.Approval == nil || p.Voice.State.Approval == nil || !textutil.SameJSON(st.Approval.ID, p.Voice.State.Approval.ID) {
		p.Voice.ApprovalBusy = false
	}
	if st.Reply != "" && st.Reply != p.Voice.State.Reply {
		p.Voice.DismissedReply = ""
	}
	if st.Error != "" && st.Error != p.Voice.State.Error {
		p.Voice.DismissedError = ""
	}
	p.Voice.State = st
	m.Refresh()
}

func (m *App) respondDesktopVoiceApproval(p *MobileDesktopPage, a interaction.Request, allow bool) {
	if p == nil || p.Conn == nil || p.Voice.ApprovalBusy {
		return
	}
	reply := interaction.Response{Action: interaction.Decline}
	if allow {
		reply.Action = interaction.Allow
		if a.Kind() == interaction.Form {
			reply.Action = interaction.Submit
			reply.Content = map[string]any{}
		}
	}
	raw, err := json.Marshal(phoneproto.LegacyResponse(a, reply))
	if err != nil {
		return
	}
	p.Voice.ApprovalBusy = true
	m.Refresh()

	conn, gen := p.Conn, p.gen
	send := m.desktopSend
	if send == nil {
		send = func(c *remote.Conn, r remote.Request) error { return c.Send(r) }
	}
	req := remote.Request{
		Op:              "respond",
		Approval:        a.ID,
		ApprovalVersion: phoneproto.ApprovalFingerprint(a),
		Response:        &reply,
		Result:          raw,
		Allow:           allow,
	}
	go func() {
		if err := send(conn, req); err != nil {
			m.onMain(gen, func() {
				if m.DesktopPage == p {
					p.Voice.ApprovalBusy = false
					p.Voice.State.Error = tr("Failed to submit: ") + err.Error()
					m.Refresh()
				}
			})
		}
	}()
}

type desktopVoiceBannerKey struct {
	available, sending, running, stopping bool
	approvalBusy                          bool
	approvalID                            string
	status, reply, errMsg, hint           string
}

func (m *App) desktopVoiceBannerState(p *MobileDesktopPage) desktopVoiceBannerKey {
	if !m.desktopVoiceAvailable(p) || p.More || p.appSwitcher || (p.keyboard && p.textFocused) {
		return desktopVoiceBannerKey{}
	}
	v := p.Voice
	k := desktopVoiceBannerKey{
		available:    true,
		sending:      v.Sending,
		running:      v.State.Running,
		stopping:     v.State.Stopping,
		approvalBusy: v.ApprovalBusy,
		status:       v.State.Status,
		hint:         v.Hint,
	}
	if v.State.Approval != nil {
		k.approvalID = string(v.State.Approval.ID)
	}
	if v.State.Reply != "" && v.State.Reply != v.DismissedReply {
		k.reply = v.State.Reply
	}
	if v.State.Error != "" && v.State.Error != v.DismissedError {
		k.errMsg = v.State.Error
	}
	return k
}

func (k desktopVoiceBannerKey) visible() bool {
	return k.available && (k.approvalID != "" || k.sending || k.running || k.errMsg != "" || k.reply != "" || k.hint != "")
}

func (m *App) desktopVoiceBanner(p *MobileDesktopPage, bottom float32) {
	key := m.desktopVoiceBannerState(p)
	if !key.visible() || p.View.W == 0 {
		return
	}
	pal := m.Pal
	width := min(p.View.W-24, 360)
	left := (p.View.W - width) / 2

	card := ui.Column().Key("desktop-voice-banner").Style(
		style.Position(style.Absolute),
		style.Left(left),
		style.Bottom(bottom),
		style.Width(width),
		style.Padding(10, 14),
		style.Gap(10),
		style.Radius(mobileRadiusCard),
		style.Background(m.groupedSurface().Alpha(0.95)),
		style.BorderWidth(0.5),
		style.BorderColor(pal.sep),
		style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: style.RGBA(0, 0, 0, 0.24)}),
	)
	if b := card.Bounds(); b.H > 0 {
		p.Voice.overlay = ui.Rect{X: left, Y: p.View.H - bottom - b.H, W: width, H: b.H}
	} else {
		// Reserve a conservative hit region on the first layout pass so touches
		// never leak to the Mac before Bounds() settles.
		const estH = 56
		p.Voice.overlay = ui.Rect{X: left, Y: p.View.H - bottom - estH, W: width, H: estH}
	}

	card.Children(func() {
		// Priority 1: inline confirmation for the ephemeral desktop session.
		if a := p.Voice.State.Approval; a != nil {
			title := tr("Confirmation needed")
			body := textutil.FirstNonEmpty(strings.TrimSpace(a.Message), strings.TrimSpace(a.Command), title)
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				widgets.Icon("microphone", 16, pal.link)
				ui.Text(title).Style(style.FontSize(m.Font(13)), style.FontWeight(600), style.TextColor(pal.ink), style.Grow(1), style.MinWidth(0))
			})
			ui.Text(body).Style(style.FontSize(m.Font(14)), style.TextColor(pal.ink), style.Width(style.Fill), style.MaxLines(3))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
				decline := m.secondaryActionButton("desktop-voice-decline", tr("Decline"), p.Voice.ApprovalBusy)
				decline.Style(style.Width(0), style.MinHeight(44), style.Grow(1))
				decline.OnClick(func() {
					mobileFeedback(mygo.Haptics.Light)
					m.respondDesktopVoiceApproval(p, *a, false)
				})
				allow := m.primaryActionButton("desktop-voice-allow", tr("Allow"), p.Voice.ApprovalBusy)
				allow.Style(style.Width(0), style.MinHeight(44), style.Grow(1))
				allow.OnClick(func() {
					mobileFeedback(mygo.Haptics.Light)
					m.respondDesktopVoiceApproval(p, *a, true)
				})
			})
			return
		}

		// Priority 2: active sending or running turn.
		if key.sending || key.running {
			statusText := tr("Running…")
			switch {
			case key.stopping:
				statusText = tr("Stopping…")
			case key.sending:
				statusText = tr("Starting…")
			case key.status != "" && key.status != model.StatusStopped:
				statusText = key.status
			}
			ui.Row().Style(style.Width(style.Fill), style.MinHeight(36), style.Gap(10), style.Align(style.Center)).Children(func() {
				if key.sending {
					ui.Spinner().Style(style.FontSize(m.Font(13)), style.TextColor(pal.link))
				} else {
					ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.NoShrink(true), style.Background(pal.link))
				}
				ui.Text(statusText).Style(style.FontSize(m.Font(14)), style.FontWeight(500), style.TextColor(pal.ink), style.Grow(1), style.MinWidth(0), style.MaxLines(2))
				stopBtn := m.phoneButton().Key("desktop-voice-stop").Style(style.MinWidth(44), style.MinHeight(44), style.Padding(0, 10), style.Justify(style.Center), style.Align(style.Center)).Label(tr("Stop")).Disabled(key.stopping)
				stopBtn.Children(func() {
					color := pal.danger
					if key.stopping {
						color = pal.muted
					}
					ui.Text(tr("Stop")).Style(style.FontSize(m.Font(14)), style.FontWeight(600), style.TextColor(color))
				})
				stopBtn.OnClick(func() {
					mobileFeedback(mygo.Haptics.Light)
					m.StopDesktopVoice(p)
				})
			})
			return
		}

		// Priority 3: error, reply, or local hint.
		msg := key.hint
		isError := false
		isReply := false
		if key.errMsg != "" {
			msg = key.errMsg
			isError = true
		} else if key.reply != "" {
			msg = key.reply
			isReply = true
		}
		ui.Row().Style(style.Width(style.Fill), style.MinHeight(36), style.Gap(10), style.Align(style.Center)).Children(func() {
			iconColor := pal.muted
			if isError {
				iconColor = pal.danger
			} else if isReply {
				iconColor = pal.link
			}
			widgets.Icon("microphone", 16, iconColor)
			textColor := pal.ink
			if isError {
				textColor = pal.danger
			} else if !isReply {
				textColor = pal.muted
			}
			ui.Text(msg).Style(style.FontSize(m.Font(14)), style.TextColor(textColor), style.Grow(1), style.MinWidth(0), style.MaxLines(4))
			dismiss := m.phoneButton().Key("desktop-voice-dismiss").Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Justify(style.Center), style.Align(style.Center)).Label(tr("Dismiss"))
			dismiss.Children(func() { widgets.Icon("x", 16, pal.muted) })
			dismiss.OnClick(func() {
				defer m.Refresh()
				if isError {
					p.Voice.DismissedError = p.Voice.State.Error
				} else if isReply {
					p.Voice.DismissedReply = p.Voice.State.Reply
				} else {
					p.Voice.Hint = ""
				}
			})
		})
	})
}
