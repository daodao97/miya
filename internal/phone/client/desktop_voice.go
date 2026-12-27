package client

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
)

type DesktopVoiceUI struct {
	State          phoneproto.DesktopVoiceState
	Sending        bool
	PendingID      string
	Hint           string
	hintSeq        int
	DismissedReply string
	DismissedError string
	ApprovalBusy   bool
}

func (m *Client) DesktopVoiceAvailable(p *MobileDesktopPage) bool {
	return m.State.DesktopVoice && p != nil && !p.WindowOnly && p.Client != nil
}

func (m *Client) ShowDesktopVoiceHint(p *MobileDesktopPage, hint string) {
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

func (m *Client) SendDesktopVoice(p *MobileDesktopPage, text string) {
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

	conn, gen := p.Conn, p.gen
	req := remote.Request{
		Op:           "desktop-voice",
		DesktopToken: token,
		RequestID:    id,
		Text:         text,
	}
	go func() {
		if err := m.write(conn, req); err != nil {
			m.onMain(gen, func() {
				if m.DesktopPage == p && p.Voice.PendingID == id {
					p.Voice.Sending, p.Voice.PendingID = false, ""
					p.Voice.State.Error = tr("Failed to send: ") + err.Error()
				}
			})
		}
	}()
	m.desktopAfter(p, 20*time.Second, func() {
		if p.Voice.Sending && p.Voice.PendingID == id {
			p.Voice.Sending, p.Voice.PendingID = false, ""
			p.Voice.State.Error = tr("Desktop voice control is not responding. Try again.")
		}
	})
}

func (m *Client) StopDesktopVoice(p *MobileDesktopPage) {
	if p == nil || p.Client == nil || p.Conn == nil {
		return
	}
	if !p.Voice.Sending && !p.Voice.State.Running {
		return
	}
	token := p.Client.Token()
	p.Voice.Sending, p.Voice.PendingID = false, ""
	p.Voice.State.Stopping = true
	conn := p.Conn
	go func() { _ = m.write(conn, remote.Request{Op: "desktop-voice-stop", DesktopToken: token}) }()
}

func (m *Client) ReceiveDesktopVoice(conn *remote.Conn, data json.RawMessage, errMsg string) {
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
}

func (m *Client) RespondDesktopVoiceApproval(p *MobileDesktopPage, a interaction.Request, allow bool) {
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
	p.Voice.ApprovalBusy = true
	conn := p.Conn
	raw, _ := json.Marshal(phoneproto.LegacyResponse(a, reply))
	version := phoneproto.ApprovalFingerprint(a)
	r := remote.Request{Op: "respond", Approval: a.ID, ApprovalVersion: version, Response: &reply, Result: raw, Allow: reply.Action == interaction.Allow}
	go func() { _ = m.write(conn, r) }()
}
