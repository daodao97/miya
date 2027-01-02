package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/appdir"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/chat/model"
	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/memory/manager"
	"miya/internal/notification"
	phoneproto "miya/internal/phone/protocol"
	phoneserver "miya/internal/phone/server"
	"miya/internal/remote"
	"miya/internal/service/workspaces"
	"miya/internal/thumbnail"
	"miya/internal/translate"
)

// phoneSession is one phone connection's state, shared by servePhoneConnection
// and the handlers of its requests. Its goroutine and the main-thread work it
// waits for through async.OnMain use it, never at the same time.
type phoneSession struct {
	c                 *Controller
	ctx               context.Context
	send              func(f remote.Frame) bool
	sendRaw           func(f remote.Frame) bool
	reportMeta        func(remote.PeerMeta)
	collaborationJobs chan remote.Request
	drafts            chan remote.Request
	translations      chan remote.Request
	gitJobs           chan remote.Request
	desktopVoiceJobs  chan remote.Request
	previews          chan previewRequest
	seqMu             sync.Mutex
	sessionID         string
	seq               uint64
	ring              []remote.Frame
	ringBytes         int
	stateDeltaEnabled bool
	hasLastStateVal   bool
	wasLoading        bool
	deviceID          string
	lastState         []byte
	lastStateVal      phoneproto.State
	sync              *phoneserver.ThreadSync
	sub               int
	subscription      remote.Request
	lastRevision      int
	lastTaskRevision  uint64
	read              *model.Thread
	fetched           bool
	pending           *PhoneSendReq
	cmdWant           string
	cmdAgent          string
	desktopVoiceToken string
	lastDesktopVoice  []byte
	pairedMu          sync.Mutex
	pairedCancel      context.CancelFunc
	pairedWG          sync.WaitGroup
}

type previewRequest struct {
	request remote.Request
	allowed bool
	hint    control.WindowHint
}

// phoneRequests answer a phone's requests by their Op; unknown ones are ignored.
var phoneRequests = map[string]func(*phoneSession, remote.Request) bool{
	"resume":               (*phoneSession).onResume,
	"resync":               (*phoneSession).onResync,
	"capabilities":         (*phoneSession).onCapabilities,
	"agent-ui":             (*phoneSession).onAgentUI,
	"ping":                 (*phoneSession).onPing,
	"desktop-preview":      (*phoneSession).onDesktopPreview,
	"desktop-action":       (*phoneSession).onDesktopPreview,
	"desktop-open":         (*phoneSession).onDesktopOpen,
	"desktop-close":        (*phoneSession).onDesktopClose,
	"desktop-voice":        (*phoneSession).onDesktopVoice,
	"desktop-voice-stop":   (*phoneSession).onDesktopVoiceStop,
	"image":                (*phoneSession).onImage,
	"project-git":          (*phoneSession).onProjectGit,
	"bots":                 (*phoneSession).onBots,
	"memory":               (*phoneSession).onMemory,
	"search-omnibar":       (*phoneSession).onOmnibarSearch,
	"collaboration":        (*phoneSession).onCollaboration,
	"automation-draft":     (*phoneSession).onAutomationDraft,
	"translate":            (*phoneSession).onTranslate,
	"translation-lookup":   (*phoneSession).onTranslationLookup,
	"translation-settings": (*phoneSession).onTranslationSettings,
	"project-icons":        (*phoneSession).onProjectIcons,
	"pin-project":          (*phoneSession).onPinProject,
	"automation-create":    (*phoneSession).onAutomationCreate,
	"automation-run":       (*phoneSession).onAutomationRun,
	"automations":          (*phoneSession).onAutomations,
	"automation-webhook":   (*phoneSession).onAutomationWebhook,
	"automation-briefing":  (*phoneSession).onAutomationBriefing,
	"automation-review":    (*phoneSession).onAutomationReview,
	"quota":                (*phoneSession).onQuota,
	"push":                 (*phoneSession).onPush,
	"read":                 (*phoneSession).onRead,
	"read-all":             (*phoneSession).onRead,
	"dismiss-waiting":      (*phoneSession).onDismissWaiting,
	"archive-thread":       (*phoneSession).onThreadLifecycle,
	"delete-thread":        (*phoneSession).onThreadLifecycle,
	"subscribe":            (*phoneSession).onSubscribe,
	"send":                 (*phoneSession).onSend,
	"send-receipt":         (*phoneSession).onSendReceipt,
	"prefetch":             (*phoneSession).onPrefetch,
	"stop-run":             (*phoneSession).onStop,
	"stop":                 (*phoneSession).onStop,
	"task":                 (*phoneSession).onTask,
	"retry":                (*phoneSession).onRetry,
	"retry-with-profile":   (*phoneSession).onRetry,
	"dequeue":              (*phoneSession).onQueueAction,
	"split-queue":          (*phoneSession).onQueueAction,
	"combine-queue":        (*phoneSession).onQueueAction,
	"steer-queued":         (*phoneSession).onQueueAction,
	"drain-queue":          (*phoneSession).onQueueAction,
	"respond":              (*phoneSession).onRespond,
	"commands":             (*phoneSession).onCommands,
	"paired-agents":        (*phoneSession).onPairedAgents,
}

// onPing replies immediately with a ping frame so a phone returning from the
// background or changing networks can verify a kept connection within seconds.
func (ps *phoneSession) onPing(remote.Request) bool {
	return ps.send(remote.Frame{Type: "ping"})
}

func (ps *phoneSession) onPinProject(r remote.Request) bool {
	if strings.TrimSpace(r.Project) == "" {
		return true
	}
	_, _ = async.OnMain(ps.ctx, ps.c.Dispatch, func() struct{} {
		ps.c.ToggleProjectPin(r.Project)
		return struct{}{}
	})
	return true
}

func (ps *phoneSession) reportPeerMeta(meta remote.PeerMeta) {
	if ps != nil && ps.reportMeta != nil {
		ps.reportMeta(meta)
	}
}

func (ps *phoneSession) reportClientRequest(r remote.Request) {
	if r.ClientID == "" && r.ClientName == "" && r.ClientOS == "" {
		return
	}
	ps.reportPeerMeta(remote.PeerMeta{
		ClientID: r.ClientID,
		Name:     r.ClientName,
		Kind:     "phone",
		OS:       r.ClientOS,
	})
}

func (ps *phoneSession) onCapabilities(r remote.Request) bool {
	if r.StateDelta {
		ps.stateDeltaEnabled = true
	}
	ps.reportClientRequest(r)
	return true
}

func (ps *phoneSession) onResync(r remote.Request) bool {
	if r.StateDelta {
		ps.stateDeltaEnabled = true
	}
	ps.reportClientRequest(r)
	ps.lastState = nil
	ps.hasLastStateVal = false
	ps.lastRevision = -1
	return true
}

func (ps *phoneSession) onResume(r remote.Request) bool {
	if r.StateDelta {
		ps.stateDeltaEnabled = true
	}
	ps.reportClientRequest(r)
	// If this connection already sent a fresh full state snapshot (e.g. on a
	// 1000ms-RTT link where Op:"resume" arrived after phoneResumeGraceWait),
	// never overwrite ps.lastState/ps.seq with stale parked state or replay
	// older state-delta frames on top of the newer snapshot.
	if len(ps.lastState) > 0 {
		_, _ = ps.c.phoneSessions.take(r.SessionID, time.Now())
		ps.seqMu.Lock()
		sid := ps.sessionID
		ps.seqMu.Unlock()
		sendRaw := ps.sendRaw
		if sendRaw == nil {
			sendRaw = ps.send
		}
		return sendRaw(remote.Frame{Type: "resumed", SessionID: sid, Error: "superseded"})
	}
	parked, ok := ps.c.phoneSessions.take(r.SessionID, time.Now())
	if ok {
		if missed, canReplay := parked.framesSince(r.ResumeSeq); canReplay {
			ps.seqMu.Lock()
			ps.sessionID = parked.sessionID
			ps.seq = parked.seq
			ps.ring = parked.ring
			ps.ringBytes = parked.ringBytes
			ps.seqMu.Unlock()

			ps.stateDeltaEnabled = ps.stateDeltaEnabled || parked.stateDeltaEnabled
			ps.hasLastStateVal = parked.hasLastStateVal
			ps.lastState = parked.lastState
			ps.lastStateVal = parked.lastStateVal
			ps.sync = parked.sync
			ps.sub = parked.sub
			ps.subscription = parked.subscription
			ps.lastRevision = parked.lastRevision
			ps.lastTaskRevision = parked.lastTaskRevision
			ps.read = parked.read
			ps.fetched = parked.fetched
			ps.deviceID = parked.deviceID
			ps.ackReplaySeq(r.ResumeSeq)

			sendRaw := ps.sendRaw
			if sendRaw == nil {
				sendRaw = ps.send
			}
			ps.seqMu.Lock()
			curSeq := ps.seq
			ps.seqMu.Unlock()
			if !sendRaw(remote.Frame{Type: "resumed", SessionID: ps.sessionID, Seq: curSeq}) {
				return false
			}
			for _, f := range missed {
				if !sendRaw(f) {
					return false
				}
			}
			return true
		}
	}
	ps.seqMu.Lock()
	sid := ps.sessionID
	ps.seqMu.Unlock()
	sendRaw := ps.sendRaw
	if sendRaw == nil {
		sendRaw = ps.send
	}
	return sendRaw(remote.Frame{Type: "resumed", SessionID: sid, Error: "expired"})
}

// onDesktopPreview answers a phone's "desktop-preview", "desktop-action" request; false ends the connection.
func (ps *phoneSession) onDesktopPreview(r remote.Request) bool {
	allowed, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() bool { return ps.c.PhoneDesktopApproval(r) })
	if !ok {
		return false
	}
	hint, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() control.WindowHint { return ps.c.phoneDesktopHint(r) })
	if !ok {
		return false
	}
	select {
	case ps.previews <- previewRequest{request: r, allowed: allowed, hint: hint}:
	default:
		data, _ := json.Marshal(control.Preview{RequestID: r.RequestID, Approval: r.Approval})
		if !ps.send(remote.Frame{Type: r.Op, Data: data, Error: "The permission window is busy. Try again later."}) {
			return false
		}
	}
	return true
}

// onDesktopOpen answers a phone's "desktop-open" request; false ends the connection.
func (ps *phoneSession) onDesktopOpen(r remote.Request) bool {
	target, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() phoneThread { return ps.c.PhoneThreadFor(r) })
	if !ok {
		return false
	}
	reply := phoneproto.DesktopReply{RequestID: r.RequestID}
	var err error
	if !desktop.Available() {
		err = fmt.Errorf("Remote desktop requires macOS 14 or later")
	} else if !conversationFreeDesktop(r) && (!target.Found || r.ServerID == "") {
		err = fmt.Errorf("Conversation is no longer on the desktop. Reopen it.")
	} else {
		var window *desktop.Window
		if r.WindowOnly {
			window = &desktop.Window{ID: r.WindowID, PID: r.WindowPID}
			allowed, alive := async.OnMain(ps.ctx, ps.c.Dispatch, func() bool { return ps.c.PhoneDesktopApproval(r) })
			if !alive {
				return false
			}
			if !allowed {
				err = fmt.Errorf("Permission request handled. Return to the conversation.")
			}
		} else if r.WindowPick {
			// Choosing a window shares no more than the full desktop the
			// person opened from the menu, so it needs no approval.
			window = &desktop.Window{}
		}
		if err == nil {
			reply.Token, err = ps.c.desktopControls().OpenWindow(ps.ctx, window)
			if err == nil && r.WindowPick && !r.WindowOnly {
				ps.c.desktopControls().AllowPick(reply.Token)
			}
			if err == nil && r.WindowOnly {
				ps.c.desktopControls().SetOnAction(reply.Token, func(window desktop.Window, action desktop.Action, before []desktop.Window) {
					actionRequest := r
					actionRequest.WindowID, actionRequest.WindowPID = window.ID, window.PID
					ps.c.ConfirmDesktopAction(ps.ctx, actionRequest, action, before)
				})
			}
		}
	}
	if err == nil && reply.Token != "" {
		ps.desktopVoiceToken = reply.Token
		ps.lastDesktopVoice = nil
		ps.reportPeerMeta(remote.PeerMeta{Activity: "remote-desktop"})
	}
	data, _ := json.Marshal(reply)
	frame := remote.Frame{Type: "desktop-open", Data: data}
	if err != nil {
		frame.Error = err.Error()
	}
	if !ps.send(frame) {
		return false
	}
	return true
}

// conversationFreeDesktop reports a request for the full desktop from a page
// with no conversation yet, as a new conversation's menu sends. A request
// that names a conversation must still find it, and an approval takeover
// always belongs to one.
func conversationFreeDesktop(r remote.Request) bool {
	return r.WindowPick && !r.WindowOnly && r.ServerID == ""
}

// onDesktopClose answers a phone's "desktop-close" request; false ends the connection.
func (ps *phoneSession) onDesktopClose(r remote.Request) bool {
	if ps.desktopVoiceToken == r.DesktopToken {
		ps.desktopVoiceToken = ""
		ps.lastDesktopVoice = nil
	}
	ps.c.desktopControls().Revoke(r.DesktopToken)
	ps.reportPeerMeta(remote.PeerMeta{ClearAct: true})
	return true
}

// onDesktopVoice queues a spoken desktop command for the active lease.
func (ps *phoneSession) onDesktopVoice(r remote.Request) bool {
	if r.DesktopToken != "" {
		ps.desktopVoiceToken = r.DesktopToken
	}
	select {
	case ps.desktopVoiceJobs <- r:
	default:
		data, _ := json.Marshal(phoneproto.DesktopVoiceState{Token: r.DesktopToken, RequestID: r.RequestID, Error: "Desktop voice control is busy. Try again shortly."})
		if !ps.send(remote.Frame{Type: "desktop-voice", RequestID: r.RequestID, Data: data, Error: "Desktop voice control is busy. Try again shortly."}) {
			return false
		}
	}
	return true
}

// onDesktopVoiceStop cancels the active ephemeral desktop voice turn.
func (ps *phoneSession) onDesktopVoiceStop(r remote.Request) bool {
	st, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() phoneproto.DesktopVoiceState {
		return ps.c.StopDesktopVoice(r.DesktopToken)
	})
	if !ok {
		return false
	}
	data, _ := json.Marshal(st)
	ps.lastDesktopVoice = data
	return ps.send(remote.Frame{Type: "desktop-voice", RequestID: r.RequestID, Data: data})
}

// onImage answers a phone's "image" request; false ends the connection.
func (ps *phoneSession) onImage(r remote.Request) bool {
	allowed := ps.sync != nil && r.Thread == ps.sub && (r.ServerID == "" || r.ServerID == ps.subscription.ServerID) && ps.sync.HasImage(r.ImageSource)
	select {
	case ps.previews <- previewRequest{request: r, allowed: allowed}:
	default:
		data, _ := json.Marshal(thumbnail.Image{Source: r.ImageSource})
		if !ps.send(remote.Frame{Type: "image", Data: data, Error: "Image preview is busy. Try again shortly."}) {
			return false
		}
	}
	return true
}

// onMemory answers a phone's "memory" request; false ends the connection.
func (ps *phoneSession) onMemory(r remote.Request) bool {
	// An advertised, read-only capability. No mobile mutation route.
	type pendingMemory struct {
		revision uint64
		result   any
		err      error
	}
	pending, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() pendingMemory {
		v, err := ps.c.Memories().Op("memoryList", manager.Request{Project: r.Project, Scope: r.MemoryScope})
		return pendingMemory{revision: ps.c.MemoryRevision, result: v, err: err}
	})
	if !ok {
		return false
	}
	result, err := pending.result, pending.err
	if d, ok := result.(async.Reply); ok && err == nil {
		result, err = d()
	}
	reply := phoneproto.MemoryResult{Revision: pending.revision, Project: r.Project, Scope: r.MemoryScope}
	frame := remote.Frame{Type: "memory"}
	if err != nil {
		frame.Error = err.Error()
	} else if list, ok := result.(manager.List); ok {
		reply.List = list
	}
	frame.Data, _ = json.Marshal(reply)
	if !ps.send(frame) {
		return false
	}
	return true
}

// onOmnibarSearch answers a phone's read-only "search-omnibar" request across
// unloaded on-disk conversation histories and shared memories.
func (ps *phoneSession) onOmnibarSearch(r remote.Request) bool {
	query := strings.TrimSpace(r.Text)
	if len([]rune(query)) < 2 {
		data, _ := json.Marshal(appmodel.OmnibarSearchResult{Query: query})
		return ps.send(remote.Frame{Type: "omnibar-search", Data: data})
	}
	type prepared struct {
		reply async.Reply
		err   error
	}
	p, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() prepared {
		rep, err := ps.c.PrepareOmnibarSearch(appmodel.OmnibarSearchRequest{Query: query, Limit: 20})
		return prepared{reply: rep, err: err}
	})
	if !ok {
		return false
	}
	frame := remote.Frame{Type: "omnibar-search"}
	if p.err != nil {
		frame.Error = p.err.Error()
	} else if p.reply != nil {
		v, err := p.reply()
		if err != nil {
			frame.Error = err.Error()
		} else {
			frame.Data, _ = json.Marshal(v)
		}
	}
	return ps.send(frame)
}

// onCollaboration answers a phone's "collaboration" request; false ends the connection.
func (ps *phoneSession) onCollaboration(r remote.Request) bool {
	select {
	case ps.collaborationJobs <- r:
	default:
		if !ps.send(collaborationPhoneFrame(r.RequestID, nil, fmt.Errorf("Collaboration requests are busy. Retry with the same request_id."))) {
			return false
		}
	}
	return true
}

// onAutomationDraft answers a phone's "automation-draft" request; false ends the connection.
func (ps *phoneSession) onAutomationDraft(r remote.Request) bool {
	select {
	case ps.drafts <- r:
	default:
		if !ps.send(phoneAutomationFormFrame(r, nil, fmt.Errorf("Another automation is being generated. Try again shortly."))) {
			return false
		}
	}
	return true
}

// onTranslationLookup answers a phone's "translation-lookup" request with
// the translations kept of its keys; false ends the connection.
func (ps *phoneSession) onTranslationLookup(r remote.Request) bool {
	data, _ := json.Marshal(phoneproto.TranslationLookupResult{RequestID: r.RequestID, Translations: translationCache().Lookup(r.Keys)})
	return ps.send(remote.Frame{Type: "translation-lookup", Data: data})
}

// onTranslationSettings keeps the settings a phone changed; the state it
// is sent next shows them. False ends the connection.
func (ps *phoneSession) onTranslationSettings(r remote.Request) bool {
	var s translate.Settings
	if json.Unmarshal(r.Translation, &s) != nil {
		return true
	}
	_, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() bool { ps.c.applyTranslationSettings(s); return true })
	return ok
}

// onTranslate answers a phone's "translate" request; false ends the connection.
func (ps *phoneSession) onTranslate(r remote.Request) bool {
	select {
	case ps.translations <- r:
	default:
		if !ps.send(phoneTranslateFrame(r, "", fmt.Errorf("Translation is busy. Try again shortly."))) {
			return false
		}
	}
	return true
}

// onAutomationCreate answers a phone's "automation-create" request; false ends the connection.
func (ps *phoneSession) onAutomationCreate(r remote.Request) bool {
	frame, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() remote.Frame { return ps.c.PhoneAutomationCreate(r) })
	if !ok || !ps.send(frame) {
		return false
	}
	return true
}

// onAutomationRun answers a phone's "automation-run" request; false ends the connection.
func (ps *phoneSession) onAutomationRun(r remote.Request) bool {
	type runPrepared struct {
		res any
		err error
	}
	prep, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() runPrepared {
		res, err := ps.c.AutomationOp("automationRunNow", automation.Request{ID: r.AutomationID})
		return runPrepared{res, err}
	})
	if !ok {
		return false
	}
	runErr := prep.err
	if d, isAsync := prep.res.(async.Reply); isAsync && runErr == nil {
		_, runErr = d()
	}
	frame, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() remote.Frame {
		result := phoneproto.AutomationRunResult{RequestID: r.RequestID}
		list, _ := ps.c.AutomationOp("automationList", automation.Request{})
		result.List, _ = list.([]automation.View)
		data, _ := json.Marshal(result)
		frame := remote.Frame{Type: "automation-run", Data: data}
		if runErr != nil {
			frame.Error = runErr.Error()
		}
		return frame
	})
	if !ok || !ps.send(frame) {
		return false
	}
	return true
}

// onAutomations answers a phone's "automations" request; false ends the connection.
func (ps *phoneSession) onAutomations(r remote.Request) bool {
	frame, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() remote.Frame {
		result, err := ps.c.AutomationOp("automationList", automation.Request{})
		frame := remote.Frame{Type: "automations"}
		if err == nil {
			frame.Data, err = json.Marshal(result)
		}
		if err != nil {
			frame.Error = err.Error()
		}
		return frame
	})
	if !ok || !ps.send(frame) {
		return false
	}
	return true
}

// onQuota answers a phone's "quota" request; false ends the connection.
func (ps *phoneSession) onQuota(r remote.Request) bool {
	if _, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() bool { ps.c.refreshQuota(); return true }); !ok {
		return false
	}
	return true
}

// onPush answers a phone's "push" request; false ends the connection.
func (ps *phoneSession) onPush(r remote.Request) bool {
	var registration notification.Registration
	var message string
	if json.Unmarshal(r.Push, &registration) != nil {
		message = "Invalid notification registration"
	} else {
		result, _ := async.OnMain(ps.ctx, ps.c.Dispatch, func() string {
			if ps.c.Push == nil {
				return "Notification service unavailable"
			}
			if err := ps.c.Push.Register(registration); err != nil {
				return err.Error()
			}
			return ""
		})
		message = result
		if message == "" {
			ps.deviceID = registration.ID
			if registration.ID != "" {
				ps.reportPeerMeta(remote.PeerMeta{ClientID: registration.ID, Kind: "phone"})
			}
			if registration.Live && !registration.Disabled {
				// Android: notifications come over this connection while it lasts.
				send := ps.send
				ps.c.Push.AttachLive(registration.ID, ps.ctx, func(b []byte) bool {
					return send(remote.Frame{Type: "notice", Data: b})
				})
			}
		}
		if message == "" && !registration.Disabled && !registration.Live {
			if _, err := notification.OpenAPNsProvider(appdir.Dir()); err != nil {
				message = "Phone registered. Check APNs on the desktop with go run ./scripts/apns status."
			}
		}
	}
	if !ps.send(remote.Frame{Type: "push", Error: message}) {
		return false
	}
	return true
}

// onRead answers a phone's "read", "read-all" request; false ends the connection.
func (ps *phoneSession) onRead(r remote.Request) bool {
	n, _ := async.OnMain(ps.ctx, ps.c.Dispatch, func() notification.PhoneState {
		if r.Op == "read" {
			ps.c.MarkPhoneCompletionRead(r)
		}
		if ps.c.Push == nil || ps.deviceID == "" {
			return notification.PhoneState{}
		}
		if r.Op == "read-all" {
			return ps.c.Push.MarkAllRead(ps.deviceID, r.ReadVersion)
		}
		target := ps.c.PhoneThreadFor(r)
		if !target.Found {
			return ps.c.Push.State(ps.deviceID)
		}
		notice := notification.Notice{Thread: fmt.Sprint(target.Thread.ID), ServerID: target.Thread.ServerID, Agent: model.ThreadAgent(target.Thread), Project: target.cwd}
		return ps.c.Push.MarkRead(ps.deviceID, notice.UnreadKey(), r.ReadVersion)
	})
	data, _ := json.Marshal(n)
	if !ps.send(remote.Frame{Type: "read", Data: data}) {
		return false
	}
	return true
}

func (ps *phoneSession) onDismissWaiting(r remote.Request) bool {
	message, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() string {
		if err := ps.c.dismissWaiting(r); err != nil {
			return err.Error()
		}
		return ""
	})
	return ok && ps.send(remote.Frame{Type: "action", Thread: r.Thread, Error: message})
}

func (ps *phoneSession) onThreadLifecycle(r remote.Request) bool {
	_, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() bool {
		target := ps.c.PhoneThreadFor(r)
		if !target.Found {
			return true
		}
		if r.Op == "delete-thread" {
			ps.c.DeleteThread(target.Thread)
		} else {
			ps.c.ArchiveThread(target.Thread)
		}
		return true
	})
	return ok && ps.send(remote.Frame{Type: "action", Thread: r.Thread})
}

// onSubscribe answers a phone's "subscribe" request; false ends the connection.
func (ps *phoneSession) onSubscribe(r remote.Request) bool {
	// Retry the same thread too: an earlier history read may have failed
	// while the desktop was still reconnecting.
	ps.subscription = r
	ps.sub, ps.lastRevision, ps.read, ps.fetched = r.Thread, -1, nil, false
	ps.sync = phoneserver.NewThreadSync(r.Have)
	return true
}

// onSend answers a phone's "send" request; false ends the connection.
func (ps *phoneSession) onSend(r remote.Request) bool {
	if len(r.RequestID) > 128 {
		return ps.send(remote.Frame{Type: "sent", RequestID: r.RequestID, Error: "Invalid send ID"})
	}
	if ps.pending != nil {
		return ps.send(remote.Frame{Type: "sent", RequestID: r.RequestID, Error: "The previous message is still being sent"})
	}
	if r.RequestID != "" {
		if ok, reply := ps.c.phoneReceipts.reserve(r.RequestID, phoneSendDigest(r)); !ok {
			return ps.send(reply)
		}
	}
	paths, err := phoneserver.SaveImages(r.Images)
	if err != nil {
		ps.c.phoneReceipts.finish(r.RequestID, 0)
		return ps.send(remote.Frame{Type: "sent", RequestID: r.RequestID, Error: err.Error()})
	}
	r.Images = nil
	ps.pending = &PhoneSendReq{Req: r, paths: paths, until: time.Now().Add(30 * time.Second)}
	return true
}

// onPrefetch answers a phone's "prefetch" request; false ends the connection.
func (ps *phoneSession) onPrefetch(r remote.Request) bool {
	async.OnMain(ps.ctx, ps.c.Dispatch, func() bool {
		if ref, ok := model.ParseThreadURL(r.Reference); ok {
			ps.c.PrefetchReference(ref)
		}
		return true
	})
	return true
}

// onStop answers a phone's "stop" request; false ends the connection.
func (ps *phoneSession) onStop(r remote.Request) bool {
	async.OnMain(ps.ctx, ps.c.Dispatch, func() bool {
		if t := ps.c.PhoneThreadFor(r); t.Found {
			if r.Op == "stop-run" {
				ps.c.stopRun(t.Thread.ID, r.RunKey)
			} else {
				ps.c.StopThread(t.Thread.ID)
			}
		}
		return true
	})
	return true
}

// onTask answers a phone's "task" request; false ends the connection.
func (ps *phoneSession) onTask(r remote.Request) bool {
	answer, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() any {
		t := ps.c.PhoneThreadFor(r)
		if !t.Found {
			return "Conversation is no longer on the desktop"
		}
		id, action, _ := strings.Cut(r.Text, " ")
		return ps.c.prepareTaskAction(t.Thread.ID, id, action)
	})
	if !ok {
		return false
	}
	message, _ := answer.(string)
	if wait, ok := answer.(async.Reply); ok {
		value, err := wait()
		if err != nil {
			message = err.Error()
		} else {
			message, _ = value.(string)
		}
	}
	if !ps.send(remote.Frame{Type: "action", Thread: r.Thread, Error: message}) {
		return false
	}
	return true
}

// Resolve the source session before applying a target chosen on the phone.
func (ps *phoneSession) onRetry(r remote.Request) bool {
	reply, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() remote.Frame {
		f := remote.Frame{Type: "action", Thread: r.Thread, RequestID: r.RequestID}
		t := ps.c.PhoneThreadFor(r)
		if !t.Found {
			f.Error = "Conversation is no longer on the desktop"
			return f
		}
		req := appmodel.RetryRequest{ThreadID: t.Thread.ID, MessageID: r.MessageID}
		if r.Op == "retry-with-profile" {
			if t.Thread.AgentDevice.ID != "" {
				f.Error = tr("Start a new conversation to change the agent computer or account")
				return f
			}
			if strings.TrimSpace(r.TargetAgent) == "" || strings.TrimSpace(r.TargetProfileID) == "" {
				f.Error = "Missing retry target"
				return f
			}
			send, err := ps.c.PhoneSendRequest(remote.Request{ProfileID: r.TargetProfileID, Options: r.Options}, nil, r.TargetAgent)
			if err != nil {
				f.Error = err.Error()
				return f
			}
			req.Agent, req.ProfileID = send.Agent, r.TargetProfileID
			req.Model, req.Effort, req.Policy, req.ExplicitSettings = send.Model, send.Effort, send.Policy, send.ExplicitSettings
		}
		if err := ps.c.retryResponse(req); err != nil {
			f.Error = err.Error()
		} else {
			ps.c.notePhoneOriginatedThread(t.Thread.ID)
			if r.Op == "retry-with-profile" {
				f.Thread = t.Thread.ID
				if ps.sub == f.Thread && (ps.subscription.ServerID == "" || ps.subscription.ServerID == r.ServerID) {
					// The previous durable ID no longer addresses this conversation.
					cur := ps.c.ThreadWithID(f.Thread)
					ps.onSubscribe(remote.Request{Thread: cur.ID, ServerID: cur.ServerID, Agent: model.ThreadAgent(cur), ProfileID: model.ThreadProfileID(cur), Project: t.cwd})
				}
			}
		}
		return f
	})
	return ok && ps.send(reply)
}

// onQueueAction answers a phone's "dequeue", "steer-queued", "drain-queue" request; false ends the connection.
func (ps *phoneSession) onQueueAction(r remote.Request) bool {
	message, _ := async.OnMain(ps.ctx, ps.c.Dispatch, func() string {
		if err := ps.c.PhoneQueueAction(r); err != nil {
			return err.Error()
		}
		return ""
	})
	if !ps.send(remote.Frame{Type: "action", Thread: r.Thread, Error: message}) {
		return false
	}
	return true
}

// onRespond answers a phone's "respond" request; false ends the connection.
func (ps *phoneSession) onRespond(r remote.Request) bool {
	message, _ := async.OnMain(ps.ctx, ps.c.Dispatch, func() string {
		if err := ps.c.PhoneApprovalResponse(r); err != nil {
			return err.Error()
		}
		return ""
	})
	data, _ := json.Marshal(phoneproto.ApprovalReply{ID: r.Approval})
	if !ps.send(remote.Frame{Type: "responded", Data: data, Error: message}) {
		return false
	}
	return true
}

// onCommands answers a phone's "commands" request; false ends the connection.
func (ps *phoneSession) onCommands(r remote.Request) bool {
	ps.cmdWant = r.Project
	ps.cmdAgent = r.Agent
	if ps.cmdAgent == "" {
		ps.cmdAgent = agentmeta.LegacyCommandAgent()
	}
	return true
}

func (ps *phoneSession) cancelPairedCatalog() {
	ps.pairedMu.Lock()
	if ps.pairedCancel != nil {
		ps.pairedCancel()
		ps.pairedCancel = nil
	}
	ps.pairedMu.Unlock()
}

func (c *Controller) phonePairedComputers() []phoneproto.PairedComputer {
	items := c.pairedWorkspaces()
	if len(items) == 0 {
		return nil
	}
	out := make([]phoneproto.PairedComputer, 0, len(items))
	for _, item := range items {
		out = append(out, phoneproto.PairedComputer{
			ID:        item.ID,
			Name:      item.Name,
			AgentOnly: item.AgentOnly(),
		})
	}
	return out
}

func (ps *phoneSession) onPairedAgents(r remote.Request) bool {
	deviceID := strings.TrimSpace(r.AgentDeviceID)
	reqID := r.RequestID
	reply := phoneproto.PairedAgentCatalogReply{RequestID: reqID, DeviceID: deviceID}
	type lookupTarget struct {
		link string
		ok   bool
	}
	target, alive := async.OnMain(ps.ctx, ps.c.Dispatch, func() lookupTarget {
		w, ok := ps.c.pairedWorkspaceByID(deviceID)
		return lookupTarget{link: w.Link, ok: ok}
	})
	if !alive {
		return false
	}
	if !target.ok {
		data, _ := json.Marshal(reply)
		return ps.send(remote.Frame{
			Type:      "paired-agents",
			RequestID: reqID,
			Data:      data,
			Error:     tr("The agent computer is no longer paired. Check your workspaces."),
		})
	}
	ps.pairedMu.Lock()
	if ps.pairedCancel != nil {
		ps.pairedCancel()
	}
	reqCtx, cancel := context.WithCancel(ps.ctx)
	ps.pairedCancel = cancel
	ps.pairedWG.Add(1)
	ps.pairedMu.Unlock()

	go func() {
		defer ps.pairedWG.Done()
		defer cancel()
		opts, err := ps.c.loadPairedCatalog(reqCtx, target.link)
		if reqCtx.Err() != nil {
			return
		}
		frame := remote.Frame{Type: "paired-agents", RequestID: reqID}
		if err != nil {
			frame.Error = workspaces.AgentConnectionMessage(err)
		} else {
			for _, o := range opts {
				po := phoneproto.PairedAgentOption{
					Agent:       o.Agent,
					ProfileID:   o.ProfileID,
					ProfileName: o.ProfileName,
					Model:       o.Model,
					Effort:      o.Effort,
					Efforts:     append([]string(nil), o.Efforts...),
				}
				for _, m := range o.Models {
					po.Models = append(po.Models, phoneproto.ModelOption{
						Value:         m.Value,
						Label:         m.Label,
						Efforts:       append([]string(nil), m.Efforts...),
						DefaultEffort: m.DefaultEffort,
					})
				}
				reply.Options = append(reply.Options, po)
			}
		}
		frame.Data, _ = json.Marshal(reply)
		_ = ps.send(frame)
	}()
	return true
}

// onAutomationBriefing reads the daily briefing's setting, or changes it
// when the request carries an automation request with action set.
func (ps *phoneSession) onAutomationBriefing(r remote.Request) bool {
	var req automation.Request
	if len(r.Automation) > 0 {
		_ = json.Unmarshal(r.Automation, &req)
	}
	frame, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() remote.Frame {
		result, err := ps.c.AutomationOp("automationBriefing", automation.Request{Action: req.Action, Data: req.Data})
		frame := remote.Frame{Type: "automation-briefing"}
		if err == nil {
			frame.Data, err = json.Marshal(result)
		}
		if err != nil {
			frame.Error = err.Error()
		}
		return frame
	})
	return ok && ps.send(frame)
}

func (ps *phoneSession) onAutomationWebhook(r remote.Request) bool {
	frame, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() remote.Frame {
		result, err := ps.c.AutomationOp("automationWebhook", automation.Request{})
		frame := remote.Frame{Type: "automation-webhook"}
		if err == nil {
			frame.Data, err = json.Marshal(result)
		}
		if err != nil {
			frame.Error = err.Error()
		}
		return frame
	})
	return ok && ps.send(frame)
}

// onAutomationReview approves, denies, revokes or marks a run handled for
// a phone, and answers with the automations as they are after it.
func (ps *phoneSession) onAutomationReview(r remote.Request) bool {
	var req automation.Request
	if len(r.Automation) > 0 {
		_ = json.Unmarshal(r.Automation, &req)
	}
	frame, ok := async.OnMain(ps.ctx, ps.c.Dispatch, func() remote.Frame {
		_, err := ps.c.AutomationOp("automationReview", automation.Request{ID: req.ID, Started: req.Started, Review: req.Review, Action: req.Action, Scope: req.Scope, Note: req.Note, Version: req.Version})
		list, _ := ps.c.AutomationOp("automationList", automation.Request{})
		frame := remote.Frame{Type: "automation-review"}
		frame.Data, _ = json.Marshal(list)
		if err != nil {
			frame.Error = err.Error()
		}
		return frame
	})
	return ok && ps.send(frame)
}
