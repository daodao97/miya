package mobile

import (
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
	phonetransfer "miya/internal/phone/transfer"
	"miya/internal/remote"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type sendDeliveryState uint8

const (
	sendDeliverySending sendDeliveryState = iota
	sendDeliveryAccepted
	sendDeliveryUncertain
	sendDeliveryRejected
)

// Pending messages belong to the phone until live history (or the desktop's
// queue) echoes them. They never enter synchronized history, Have or disk caches.
type mobilePendingSend struct {
	Message              model.Message
	request              remote.Request
	desktop              string
	thread               int
	attempt              uint64
	epoch                uint64
	beforeMessages       map[int]bool
	beforeQueue          map[int]bool
	beforeUsers          int
	retainedImages       map[string]bool
	acknowledged, echoed bool
	echoedByID           bool
	delivery             sendDeliveryState
	waitingForConnection bool
	checkingReceipt      bool
	failure, stage       string
}

type mobileSendProjection struct {
	open, revision int
	epoch          uint64
	messages       []model.Message
}

// BeginSend moves the submitted draft and photos into the conversation at once.
// Upload and acknowledgement must not own or later clear the next draft.
func (m *App) BeginSend(r remote.Request, images []string) {
	if r.Agent == "" {
		r.Agent = m.composerAgent()
	}
	m.nextSendID--
	p := &mobilePendingSend{
		Message: model.Message{ID: m.nextSendID, Role: "user", Content: r.Text,
			Images: append([]string(nil), images...), SentAtMs: time.Now().UnixMilli()},
		request: r, desktop: m.Link, thread: m.Open, epoch: m.composerEpoch,
		beforeMessages: map[int]bool{}, beforeQueue: map[int]bool{},
	}
	cur := m.Viewer.Current()
	p.remember(cur)
	for _, msg := range cur.Messages {
		if p.matches(msg) {
			p.beforeUsers++
		}
	}
	m.Outbox = append(m.Outbox, p)
	m.pendingProjection = nil
	m.sending, m.Sending, m.SendErr = p, true, ""
	p.stage = sendStage(images)
	m.Draft, m.Images = "", nil
	clear(m.recent.picked)
	m.View.Groups = conversation.GroupCache{}
	id := m.Open
	if id == 0 {
		id = -1
	}
	m.View.ListFor(id).ScrollToEnd()
	m.Refresh()
}

func sendStage(images []string) string {
	if len(images) > 0 {
		return tr("Uploading images…")
	}
	return tr("Sending…")
}

// remember marks t's current messages and queue as not being this send.
func (p *mobilePendingSend) remember(t model.Thread) {
	for _, msg := range t.Messages {
		p.beforeMessages[msg.ID] = true
	}
	for _, q := range t.Queue {
		p.beforeQueue[q.ID] = true
	}
}

// composingNewThread reports whether the composer still shows p's new conversation.
func (m *App) composingNewThread(p *mobilePendingSend) bool {
	return m.Open == 0 && m.NewProject == p.request.Project && m.composerEpoch == p.epoch
}

func (m *App) unsupportedAgentTags(text string) bool {
	return (m.State.Collaboration == nil || m.State.Collaboration.Version < 1) && model.HasAgentReferences(text, nil)
}

// A fresh desktop state includes the capabilities of the new connection.
func (m *App) resumePendingSend() {
	p := m.sending
	if p == nil || !p.waitingForConnection || p.desktop != m.Link || m.Conn == nil {
		return
	}
	if p.checkingReceipt {
		p.waitingForConnection = false
		if !m.State.SendReceipts {
			m.failPendingSendWithState(tr("Connection lost. The message may not have been sent."), sendDeliveryUncertain)
			return
		}
		conn, gen, id := m.Conn, m.Generation, p.request.RequestID
		go func() {
			if err := conn.Send(remote.Request{Op: "send-receipt", RequestID: id}); err != nil {
				m.onMain(gen, func() {
					if m.sending == p && m.Conn == conn && p.checkingReceipt {
						m.failPendingSendWithState(tr("Connection lost. The message may not have been sent."), sendDeliveryUncertain)
					}
				})
			}
		}()
		return
	}
	if m.unsupportedAgentTags(p.request.Text) {
		m.failPendingSend(tr("Update the Miya background service to use Agent tags"))
		return
	}
	p.waitingForConnection = false
	p.stage = sendStage(p.Message.Images)
	m.transmitSend(p)
}

func (m *App) transmitSend(p *mobilePendingSend) {
	conn, gen := m.Conn, m.Generation
	waitApproval := m.lastApprovalWrite
	p.checkingReceipt = false
	if m.State.SendReceipts && p.request.RequestID == "" {
		p.request.RequestID = rand.Text()
	}
	if !m.State.SendReceipts {
		p.request.RequestID = ""
	}
	p.attempt++
	attempt := p.attempt
	paths := append([]string(nil), p.Message.Images...)
	r := p.request
	optimizeRemote := conn != nil && conn.Transport() != "lan"
	go func() {
		images, err := phonetransfer.ReadImagesForLink(paths, optimizeRemote)
		if err == nil {
			if waitApproval != nil {
				<-waitApproval
			}
			r.Images = images
			err = conn.Send(r)
		}
		m.onMain(gen, func() {
			if m.sending != p || p.attempt != attempt {
				return
			}
			if err != nil {
				// If an attachment upload was interrupted before the control
				// Request touched the socket, the desktop never saw this send;
				// automatically wait for the background reconnect and resume.
				if remote.IsBeforeControlWrite(err) && m.Cancel != nil && p.desktop == m.Link {
					p.waitingForConnection = true
					p.checkingReceipt = false
					p.stage = tr("Will send when the desktop reconnects…")
					m.retryNow()
				} else {
					m.failPendingSend(tr("Failed to send: ") + err.Error())
				}
			} else {
				p.stage = tr("Waiting for desktop…")
			}
			uiruntime.Invalidate()
		})
	}()
}

func (m *App) interruptPendingSend(keepWaiting bool) {
	if p := m.sending; p != nil {
		if keepWaiting && p.request.RequestID != "" {
			p.attempt++ // Ignore a late write callback from the old connection.
			p.checkingReceipt, p.waitingForConnection = true, true
			p.stage = tr("Checking delivery…")
			return
		}
		if !p.waitingForConnection {
			m.failPendingSendWithState(tr("Connection lost. The message may not have been sent."), sendDeliveryUncertain)
		} else if !keepWaiting {
			m.failPendingSend(tr("Not connected to desktop"))
		}
	}
}

func (m *App) failPendingSend(message string) {
	m.failPendingSendWithState(message, sendDeliveryRejected)
}

func (m *App) failPendingSendWithState(message string, state sendDeliveryState) {
	if p := m.sending; p != nil {
		p.failure, p.waitingForConnection, p.checkingReceipt = message, false, false
		p.delivery = state
		// If an explicit rejection arrives after a heuristic text match,
		// the earlier message belonged to another source; restore this entry
		// so the error and retry/edit controls stay visible.
		if state == sendDeliveryRejected && p.echoed && !p.echoedByID {
			p.echoed = false
			p.retainedImages = nil
			cur := m.Viewer.Current()
			p.remember(cur)
			seen := 0
			for _, msg := range cur.Messages {
				if p.matches(msg) {
					seen++
				}
			}
			p.beforeUsers = max(p.beforeUsers, seen)
			m.pendingProjection = nil
			m.View.Groups = conversation.GroupCache{}
		}
	}
	m.sending, m.Sending = nil, false
	m.prunePendingSends()
	m.updateStreamKeepRunning()
}

func (m *App) retrySend(p *mobilePendingSend) {
	if m.Sending || p.desktop != m.Link {
		return
	}
	if m.Conn == nil {
		p.failure = m.disconnectedSendError()
		return
	}
	if p.delivery == sendDeliveryRejected {
		p.request.RequestID = ""
	}
	p.failure, p.stage = "", sendStage(p.Message.Images)
	p.delivery, p.echoed, p.echoedByID, p.acknowledged = sendDeliverySending, false, false, false
	cur := m.Viewer.Current()
	p.remember(cur)
	seen := 0
	for _, msg := range cur.Messages {
		if p.matches(msg) {
			seen++
		}
	}
	p.beforeUsers = max(p.beforeUsers, seen)
	m.pendingProjection = nil
	m.sending, m.Sending, m.SendErr = p, true, ""
	m.transmitSend(p)
}

func (m *App) editPendingSend(p *mobilePendingSend) {
	if m.Sending || m.Draft != "" || len(m.Images) != 0 {
		return
	}
	m.Draft, m.Images = p.Message.Content, p.Message.Images
	p.Message.Images = nil // the composer owns the files again
	p.echoed = true
	m.prunePendingSends()
}

func (m *App) pendingFor(p *mobilePendingSend, cur model.Thread) bool {
	if p.desktop != m.Link {
		return false
	}
	if p.thread == 0 {
		return m.composingNewThread(p)
	}
	if p.request.ServerID != "" && cur.ServerID != "" {
		return p.request.ServerID == cur.ServerID && (p.request.Agent == "" || p.request.Agent == model.ThreadAgent(cur))
	}
	return p.thread == m.Open && cur.ID == m.Open
}

// PendingSendThread overlays local messages without mutating authoritative data.
func (m *App) PendingSendThread(cur model.Thread) (model.Thread, bool) {
	shown := false
	cache := m.pendingProjection
	valid := cache != nil && cache.open == m.Open && cache.epoch == m.composerEpoch && cache.revision == m.Viewer.Revision()
	for _, p := range m.Outbox {
		if p.echoed || !m.pendingFor(p, cur) {
			continue
		}
		if !shown {
			if m.Open == 0 {
				cur = model.Thread{ID: -1, Agent: m.NewAgent, AgentDevice: m.activeAgentDevice()}
			}
			cur.Loading = false
			shown = true
			if valid {
				cur.Messages = cache.messages
				return cur, true
			}
			cur.Messages = append([]model.Message(nil), cur.Messages...)
		}
		cur.Messages = append(cur.Messages, p.Message)
	}
	if shown {
		m.pendingProjection = &mobileSendProjection{open: m.Open, epoch: m.composerEpoch, revision: m.Viewer.Revision(), messages: cur.Messages}
	}
	return cur, shown
}

func samePendingText(a, b string) bool {
	return strings.TrimSpace(withoutFileLines(appmodel.ThreadContextDisplay(a))) == strings.TrimSpace(withoutFileLines(appmodel.ThreadContextDisplay(b)))
}

// withoutFileLines is text without the "📎 name" lines the desktop adds for
// the attachments it does not show as images, as a phone's videos.
func withoutFileLines(text string) string {
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.HasPrefix(lines[len(lines)-1], "📎 ") {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func (p *mobilePendingSend) matches(msg model.Message) bool {
	if msg.Role != "user" || msg.From != nil {
		return false
	}
	if msg.ClientSendID != "" {
		return p.request.RequestID != "" && msg.ClientSendID == p.request.RequestID
	}
	return samePendingText(msg.Content, p.Message.Content) && max(len(msg.Images), len(msg.Attachments)) >= len(p.Message.Images)
}

func (m *App) receivePendingSends(t model.Thread) {
	if len(m.Outbox) == 0 {
		return
	}
	m.pendingProjection = nil
	usedMessages, usedQueue := map[int]bool{}, map[int]bool{}
	for _, p := range m.Outbox {
		if p.echoed || !m.pendingFor(p, t) {
			continue
		}
		// Explicitly rejected sends were never accepted by the desktop;
		// another source's identical text must never clear their retry UI.
		if p.delivery == sendDeliveryRejected {
			p.remember(t)
			continue
		}
		if !p.waitingForConnection && p.request.ServerID == "" && t.ServerID != "" {
			p.request.ServerID = t.ServerID
		}
		// Prefer deterministic ClientSendID correlation when present.
		if !p.waitingForConnection && p.request.RequestID != "" {
			for _, msg := range t.Messages {
				if msg.Role == "user" && msg.From == nil && msg.ClientSendID == p.request.RequestID && !usedMessages[msg.ID] {
					p.echoed, p.echoedByID, usedMessages[msg.ID] = true, true, true
					p.retainedImages = m.keepSentImagePreviews(p.Message.Images, msg.Images)
					break
				}
			}
			if !p.echoed {
				for _, q := range t.Queue {
					if q.From == nil && q.ClientSendID == p.request.RequestID && !usedQueue[q.ID] {
						p.echoed, p.echoedByID, usedQueue[q.ID] = true, true, true
						break
					}
				}
			}
		}
		seen := 0
		if !p.echoed {
			for _, msg := range t.Messages {
				if !p.matches(msg) {
					continue
				}
				seen++
				// Resuming a thread can replace every runtime ID in its old
				// history. Those earlier occurrences are still not this send.
				if !p.waitingForConnection && seen > p.beforeUsers && !p.beforeMessages[msg.ID] && !usedMessages[msg.ID] {
					p.echoed, usedMessages[msg.ID] = true, true
					p.retainedImages = m.keepSentImagePreviews(p.Message.Images, msg.Images)
					break
				}
			}
		}
		if !p.waitingForConnection && !p.echoed {
			for _, q := range t.Queue {
				if q.From != nil {
					continue
				}
				if q.ClientSendID != "" && q.ClientSendID != p.request.RequestID {
					continue
				}
				if !p.beforeQueue[q.ID] && !usedQueue[q.ID] && samePendingText(q.Text, p.Message.Content) && len(q.Attachments) >= len(p.Message.Images) {
					p.echoed, usedQueue[q.ID] = true, true
					break
				}
			}
		}
		// An older echo must not satisfy a later identical send on the next
		// metadata-only delta, after the earlier preview has been removed.
		p.remember(t)
		if !p.echoed {
			p.beforeUsers = max(p.beforeUsers, seen)
		}
	}
	m.prunePendingSends()
}

func (m *App) prunePendingSends() {
	before := len(m.Outbox)
	kept := m.Outbox[:0]
	for _, p := range m.Outbox {
		if p.echoed && m.sending != p {
			for _, path := range p.Message.Images {
				if !p.retainedImages[path] {
					go os.Remove(path)
				}
			}
			continue
		}
		kept = append(kept, p)
	}
	clear(m.Outbox[len(kept):])
	m.Outbox = kept
	if len(kept) != before {
		m.pendingProjection = nil
		m.View.Groups = conversation.GroupCache{}
	}
}

func (m *App) pendingSendStatus() {
	for _, p := range m.Outbox {
		if p.echoed || !m.pendingFor(p, m.Viewer.Current()) {
			continue
		}
		// The status fades in under the message, its stage crossing over as
		// it changes, and fades out once the conversation shows the message.
		ui.Column().Key(fmt.Sprintf("pending-send-status:%d", p.Message.ID)).Style(s.Width(s.Fill), s.Gap(6), s.Padding(6, 12)).Style(widgets.CrossFade).Children(func() {
			if p.failure != "" {
				ui.Text(p.failure).Style(s.FontSize(m.Font(12)), s.TextColor(widgets.Danger), s.Width(s.Fill), s.MaxLines(2))
				ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
					m.pill("retry", tr("Retry send"), false).Disabled(m.Sending).OnClick(func() {
						defer m.Refresh()
						m.retrySend(p)
					})
					m.pill("edit", tr("Edit message"), false).Disabled(m.Sending || m.Draft != "" || len(m.Images) != 0).OnClick(func() {
						defer m.Refresh()
						m.editPendingSend(p)
					})
				})
				return
			}
			label := p.stage
			if p.acknowledged {
				label = tr("Syncing conversation…")
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Spinner().Style(s.FontSize(m.Font(12)), s.TextColor(m.Pal.muted))
				ui.Text(label).Style(s.FontSize(m.Font(12)), s.TextColor(m.Pal.muted)).ContentTransition(ui.ContentTransition{})
			})
		})
	}
}

func (m *App) receiveSendFrame(f remote.Frame) {
	p := m.sending
	if p == nil || f.RequestID != p.request.RequestID {
		return
	}
	if f.Type == "send-receipt" {
		if !p.checkingReceipt {
			return
		}
		if f.Thread == 0 {
			defer m.Refresh()
			m.failPendingSendWithState(tr("Connection lost. The message may not have been sent."), sendDeliveryUncertain)
			mobileFeedback(mygo.Haptics.Error)
			return
		}
	}
	m.Sent(f.Thread, f.Error)
}

// Sent applies acknowledgement to the submitted message, never to the current
// composer or a different conversation the user opened during upload.
func (m *App) Sent(id int, msg string) {
	p := m.sending
	if !m.Sending || p == nil || p.waitingForConnection {
		return
	}
	defer m.Refresh()
	if msg != "" {
		m.failPendingSendWithState(msg, sendDeliveryRejected)
		mobileFeedback(mygo.Haptics.Error)
		return
	}
	mobileFeedback(mygo.Haptics.Light)
	m.sending, m.Sending, m.SendErr = nil, false, ""
	p.acknowledged = true
	p.delivery = sendDeliveryAccepted
	wasNew := p.thread == 0
	if id != 0 {
		p.thread = id
		m.recordMobileSubmittedThread(id)
	}
	if wasNew && id != 0 && m.composingNewThread(p) {
		m.Open = id
		// A receipt can precede the sidebar snapshot. Keep the original bot
		// home bound until it can be resolved by thread ID.
		if m.chatBot(m.NewProject).ID == "" {
			m.NewProject = ""
		}
		var device model.AgentDevice
		if p.request.AgentDeviceID != "" {
			device = model.AgentDevice{
				ID:          p.request.AgentDeviceID,
				Name:        p.request.AgentDeviceName,
				ProfileID:   p.request.ProfileID,
				ProfileName: p.request.AgentProfileName,
			}
		}
		m.ShowThread(model.Thread{ID: id, Agent: p.request.Agent, ProfileID: p.request.ProfileID, AgentDevice: device, Loading: true})
		m.Subscribe(id)
	}
	m.receivePendingSends(m.Viewer.Current())
	if id != 0 && m.Open == id {
		m.View.ListFor(id).ScrollToEnd()
	}
	m.updateStreamKeepRunning()
}
