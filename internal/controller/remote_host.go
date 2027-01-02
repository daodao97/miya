package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/antigravity"
	"miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	"miya/internal/agent/claude/native/transcript"
	codex "miya/internal/agent/codex/native"
	codexprojection "miya/internal/agent/codex/projection"
	piagent "miya/internal/agent/pi"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/history"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
	"miya/internal/desktop"
	phoneproto "miya/internal/phone/protocol"
	phoneserver "miya/internal/phone/server"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	"miya/internal/thumbnail"
	"miya/internal/uiruntime"
)

// The desktop shows its state to phones; nothing a phone sends changes it.
// Each phone polls the controller on the main thread and is sent only what
// changed: the project and conversation list, and the messages of the one
// conversation it has open.
const (
	phonePollInterval = 400 * time.Millisecond
	phonePingInterval = 15 * time.Second
)

func (c *Controller) PhoneSnapshot() phoneproto.State {
	return c.phoneSnapshot(c.followUpTasks())
}

func (c *Controller) phoneSnapshot(followUps map[string][]model.ThreadTask) phoneproto.State {
	translation := c.Translation
	s := phoneproto.State{DesktopControl: desktop.Available(), ReferenceSource: c.ReferenceSource, MemoryRevision: c.MemoryRevision, BotsRevision: c.BotsRevision, AutomationRevision: c.AutomationRevision, BotsSupported: true, Bots: c.BotViews(), TranslationRevision: c.TranslationRevision, Translation: &translation, Translating: translatingKeys(), Memory: c.Memories().Store != nil, Files: true, RemoteFiles: true, WebPorts: true, WebServices: true, Runtime: true, FileReferences: true, Automations: c.Auto != nil, Status: c.Status(), Approvals: c.Approvals(), Agents: c.phoneAgentOptions(), PairedComputers: c.phonePairedComputers(), Profiles: c.ProfileViews(), ProfileDefaults: c.ProfileDefaults(), Quotas: c.PhoneQuotas()}
	s.TurnControls = true
	s.SendReceipts = true
	s.ProfileRetry = true
	s.AgentUIs = c.uiStore.List()
	if len(s.Bots) > 0 {
		s.BotThreads = make(map[string][]model.Thread, len(s.Bots))
		for _, b := range s.Bots {
			threads := c.ProjectCache[b.HomePath]
			if b.HomePath == c.Cwd {
				threads = c.Threads()
			}
			listed := make([]model.Thread, 0, len(threads))
			for _, t := range threads {
				listed = append(listed, c.withFollowUps(model.ListThread(t), followUps))
			}
			s.BotThreads[b.HomePath] = msgfmt.DisplayedThreads(listed, true)
		}
	}
	s.CompletionUnread = make(map[string]int64, len(c.DesktopUnread))
	for key, version := range c.DesktopUnread {
		s.CompletionUnread[key] = version
	}
	s.Waiting, s.WaitingVersions = c.waitingSnapshot()
	s.Collaboration = c.CollaborationCapabilities()
	s.ProjectGit = true
	s.ProjectGitReview = true
	shown := c.projectIconsVisible()
	s.ProjectIcons, s.ProjectIconsShown = shown, &shown
	s.DesktopWindows = s.DesktopControl
	s.DesktopVoice = s.DesktopControl
	s.AutomationRun = c.Auto != nil
	s.AutomationCreate = c.Auto != nil
	s.Translate = true
	s.AutomationWebhook = c.Auto != nil
	s.AutomationBriefing = c.Auto != nil
	s.AutomationReview = c.Auto != nil
	s.Agent = c.newConversationAgent()
	if c.Model != nil {
		s.Model = c.Model()
	}
	if c.Effort != nil {
		s.Effort = c.Effort()
	}
	projects := c.Projects()
	found := false
	for _, p := range projects {
		if p.Path == c.Cwd {
			found = true
		}
	}
	if !found {
		projects = append([]projectmodel.Project{{Name: filepath.Base(c.Cwd), Path: c.Cwd}}, projects...)
	}
	for _, p := range projects {
		if c.isInternalWorkspace(p.Path) {
			continue
		}
		threads := c.ProjectCache[p.Path]
		if p.Path == c.Cwd {
			threads = c.Threads()
		}
		pp := model.ProjectSnapshot{Name: p.Name, Path: p.Path, Current: p.Path == c.Cwd, Pinned: p.Pinned, Threads: make([]model.Thread, 0, len(threads))}
		for _, t := range threads {
			pp.Threads = append(pp.Threads, c.withFollowUps(model.ListThread(t), followUps))
		}
		pp.Threads = msgfmt.DisplayedThreads(pp.Threads, true)
		s.Projects = append(s.Projects, pp)
	}

	return s
}

type phoneThread struct {
	Thread          model.Thread
	Found           bool
	cwd             string
	client          *codex.Client
	agyBinary       string
	agyEnv          []string
	claudeConfigDir string
	piConfigDir     string
}

func (c *Controller) phoneThread(id int) phoneThread {
	for _, t := range c.Threads() {
		if t.ID == id {
			return c.phoneThreadSnapshot(t, c.Cwd)
		}
	}
	for path, threads := range c.ProjectCache {
		if path == c.Cwd {
			continue
		}
		for _, t := range threads {
			if t.ID == id {
				return c.phoneThreadSnapshot(t, path)
			}
		}
	}
	return phoneThread{}
}

// A stable identity must never fall back to a number reused by another thread.
func (c *Controller) PhoneThreadFor(r remote.Request) phoneThread {
	if r.ServerID == "" {
		return c.phoneThread(r.Thread)
	}
	match := func(t model.Thread, path string) bool {
		return t.ServerID == r.ServerID && (r.Agent == "" || model.ThreadAgent(t) == r.Agent) &&
			(r.ProfileID == "" || model.ThreadProfileID(t) == r.ProfileID) &&
			(r.Project == "" || path == r.Project)
	}
	for _, t := range c.Threads() {
		if match(t, c.Cwd) {
			return c.phoneThreadSnapshot(t, c.Cwd)
		}
	}
	for path, threads := range c.ProjectCache {
		if path == c.Cwd {
			continue // the active workspace has a newer, authoritative list
		}
		for _, t := range threads {
			if match(t, path) {
				return c.phoneThreadSnapshot(t, path)
			}
		}
	}
	return phoneThread{}
}

// servePhone keeps one phone up to date until it disconnects.
func (c *Controller) ServePhone(ctx context.Context, conn *remote.Conn) {
	c.ServePhoneConnection(ctx, conn)
}

// sendPhonePreview runs only in a bounded worker. Its caller snapshots the
// subscription authorization; requests before subscribe still check history.
func (c *Controller) SendPhonePreview(ctx context.Context, conn phoneConnection, r remote.Request, allowed bool, send func(remote.Frame) bool) bool {
	img := thumbnail.Image{Source: r.ImageSource}
	var imageErr error
	if !allowed {
		// A cached message can request its image before subscribe
		// finishes. Validate against that conversation's history too.
		target, ok := async.OnMain(ctx, c.Dispatch, func() phoneThread { return c.PhoneThreadFor(r) })
		if !ok {
			return false
		}
		if target.Found {
			messages := target.Thread.Messages
			if !phoneserver.HasHistory(target.Thread) {
				messages, _ = readOnlyHistory(ctx, target)
			}
			for _, message := range messages {
				if phoneserver.MessageHasImage(message, r.ImageSource) {
					allowed = true
					break
				}
			}
		}
	}
	if !allowed {
		imageErr = fmt.Errorf("Image is not in the current conversation")
	} else {
		source := r.ImageSource
		if canon := phoneproto.CanonicalLocalImageURI(source); canon != "" {
			source = canon
		}
		img.Data, imageErr = thumbnail.File(source)
	}
	if imageErr == nil {
		if transport, ok := conn.(interface{ SendImage(string, []byte) error }); ok {
			if err := transport.SendImage(img.Source, img.Data); err == nil {
				return true
			} else {
				imageErr = err
				img.Data = nil
			}
		}
	}
	data, _ := json.Marshal(img)
	frame := remote.Frame{Type: "image", Data: data}
	if imageErr != nil {
		frame.Error = imageErr.Error()
	}
	return send(frame)
}

type phoneConnection interface {
	Send(any) error
	Receive(any) error
	CompressSends() error
}

func (c *Controller) ServePhoneConnection(ctx context.Context, conn phoneConnection) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	host, _ := os.Hostname()
	var lastSent atomic.Int64
	lastSent.Store(time.Now().UnixNano())
	sessionID := newPhoneSessionID()
	var ps *phoneSession
	sendRaw := func(f remote.Frame) bool {
		if conn.Send(f) != nil {
			return false
		}
		lastSent.Store(time.Now().UnixNano())
		return true
	}
	send := func(f remote.Frame) bool {
		if ps != nil {
			ps.assignAndRecordSeq(&f)
		}
		return sendRaw(f)
	}
	hello := remote.Frame{Type: "hello", Version: remote.ProtocolVersion, Host: host, SessionID: sessionID, PingReply: true, EchoUDP: true}
	if transport, ok := conn.(interface{ AttachmentToken() string }); ok {
		hello.AttachmentToken = transport.AttachmentToken()
	}
	if transport, ok := conn.(interface{ LANAddrs() []string }); ok {
		hello.LANAddrs = transport.LANAddrs()
	}
	if transport, ok := conn.(interface{ HasDesktopUDP() bool }); ok {
		hello.DesktopUDP = transport.HasDesktopUDP()
	}
	if transport, ok := conn.(interface{ UpdatedLink() string }); ok {
		hello.UpdatedLink = transport.UpdatedLink()
	}
	if !sendRaw(hello) {
		return
	}
	// Conversations are markdown and tool output, which compress well.
	if conn.CompressSends() != nil {
		return
	}
	c.Dispatch(func() { c.watchPhoneQuotas(ctx) })
	requests := make(chan remote.Request)
	collaborationJobs := make(chan remote.Request, 8)
	collaborationDone := make(chan struct{})
	go func() {
		defer close(collaborationDone)
		for {
			select {
			case r := <-collaborationJobs:
				if !send(c.PhoneCollaboration(ctx, r)) {
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); <-collaborationDone }()
	drafts := make(chan remote.Request, 1)
	draftDone := make(chan struct{})
	go func() {
		defer close(draftDone)
		for {
			select {
			case r := <-drafts:
				if !send(c.phoneAutomationDraft(ctx, r)) {
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); <-draftDone }()
	translations := make(chan remote.Request, 4)
	translateDone := make(chan struct{})
	go func() {
		defer close(translateDone)
		for {
			select {
			case r := <-translations:
				if !send(c.phoneTranslate(ctx, r)) {
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); <-translateDone }()
	go func() {
		defer close(requests)
		defer cancel() // Revoke desktop control immediately when Receive sees EOF.
		for {
			var r remote.Request
			if conn.Receive(&r) != nil {
				return
			}
			select {
			case requests <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	previews := make(chan previewRequest, 8)
	workersDone := make(chan struct{}, 2)
	for range 2 {
		go func() {
			defer func() { workersDone <- struct{}{} }()
			for {
				select {
				case task := <-previews:
					if task.request.Op == "desktop-action" {
						c.sendPhoneDesktopAction(ctx, task.request, task.allowed, send)
						continue
					}
					if task.request.Op == "desktop-preview" {
						c.sendPhoneDesktopPreview(ctx, task.request, task.allowed, task.hint, send)
						continue
					}
					if !c.SendPhonePreview(ctx, conn, task.request, task.allowed, send) {
						cancel()
						return
					}
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	defer func() {
		cancel()
		for range 2 {
			<-workersDone
		}
	}()
	ticker := time.NewTicker(phonePollInterval)
	defer ticker.Stop()
	currentPoll := phonePollInterval
	gitJobs := make(chan remote.Request, 4)
	desktopVoiceJobs := make(chan remote.Request, 2)
	var reportMeta func(remote.PeerMeta)
	if reporter, ok := conn.(interface{ ReportMeta(remote.PeerMeta) }); ok {
		reportMeta = reporter.ReportMeta
	}
	ps = &phoneSession{c: c, ctx: ctx, send: send, sendRaw: sendRaw, reportMeta: reportMeta, sessionID: sessionID, collaborationJobs: collaborationJobs, drafts: drafts, translations: translations, previews: previews, gitJobs: gitJobs, desktopVoiceJobs: desktopVoiceJobs, lastRevision: -1}
	defer func() {
		activeRemoteFiles.remove(c, ps)
		c.phoneSessions.park(ps, time.Now())
		if p := ps.pending; p != nil {
			// Serialize abandonment after any queued submission, even if OnMain
			// returned early because the transport went away.
			c.Dispatch(func() { c.phoneReceipts.finish(p.Req.RequestID, 0) })
		}
	}()
	gitDone := make(chan struct{})
	go func() {
		defer close(gitDone)
		for {
			select {
			case request := <-gitJobs:
				if ctx.Err() != nil || !send(ps.projectGitFrame(request)) {
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); <-gitDone }()
	desktopVoiceDone := make(chan struct{})
	go func() {
		defer close(desktopVoiceDone)
		for {
			select {
			case request := <-desktopVoiceJobs:
				if ctx.Err() != nil || !send(c.handleDesktopVoice(ctx, request)) {
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() {
		cancel()
		ps.cancelPairedCatalog()
		ps.pairedWG.Wait()
		<-desktopVoiceDone
	}()
	type snapshot struct {
		state        phoneproto.State
		revision     int
		t            phoneThread
		from         string
		tasks        *dg.Manager
		tasksRev     uint64
		loading      bool
		desktopVoice phoneproto.DesktopVoiceState
	}
	handleRequest := func(r remote.Request) bool {
		if r.StateDelta {
			ps.stateDeltaEnabled = true
		}
		if r.AckSeq > 0 {
			ps.ackReplaySeq(r.AckSeq)
		}
		if h := phoneRequests[r.Op]; h != nil && !h(ps, r) {
			return false
		}
		return true
	}
	// When a warm session was recently parked (e.g. across a brief cellular drop),
	// give the reconnecting phone a short grace window to send Op:"resume" before
	// computing and pushing a full initial State snapshot.
	if c.phoneSessions.hasParked(time.Now()) {
		resumeTimer := time.NewTimer(phoneResumeGraceWait)
		select {
		case <-ctx.Done():
			resumeTimer.Stop()
			return
		case r, ok := <-requests:
			resumeTimer.Stop()
			if !ok || !handleRequest(r) {
				return
			}
		case <-resumeTimer.C:
		}
	}
	for {
		want := ps.sub
		ref := ps.subscription
		voiceToken := ps.desktopVoiceToken
		s, ok := async.OnMain(ctx, c.Dispatch, func() snapshot {
			if ctx.Err() == nil {
				c.refreshPhoneQuotas(time.Now())
			}
			followUps := c.followUpTasks()
			v := snapshot{state: c.phoneSnapshot(followUps), revision: c.Revision(),
				loading: c.Connecting || !c.Ready() || c.HistoryStatus() == "Loading conversations…"}
			if ps.deviceID != "" && c.Push != nil {
				v.state.Notifications = c.Push.State(ps.deviceID)
			}
			if want != 0 || ref.ServerID != "" {
				v.t = c.PhoneThreadFor(ref)
				v.t.Thread = c.withFollowUps(v.t.Thread, followUps)
				v.from, v.tasks = c.ThreadRef(v.t.Thread).URL(), c.delegationManager()
				if v.tasks != nil {
					v.tasksRev = v.tasks.Revision()
				}
			}
			if voiceToken != "" {
				v.desktopVoice = c.DesktopVoiceSnapshot(voiceToken)
			}
			return v
		})
		if !ok {
			return
		}
		if data, err := json.Marshal(s.state); err == nil && !bytes.Equal(data, ps.lastState) {
			wasFirstState := len(ps.lastState) == 0
			sentOK := true
			if ps.stateDeltaEnabled && ps.hasLastStateVal && !wasFirstState {
				deltaJSON, changed, useFull := phoneproto.ComputeStateDelta(ps.lastStateVal, s.state, data)
				if changed {
					if useFull {
						sentOK = send(remote.Frame{Type: "state", Data: data})
					} else {
						sentOK = send(remote.Frame{Type: "state-delta", Data: deltaJSON})
					}
				}
			} else {
				sentOK = send(remote.Frame{Type: "state", Data: data})
			}
			if !sentOK {
				return
			}
			ps.lastState = data
			ps.lastStateVal = s.state
			ps.hasLastStateVal = true
			// A startup list or background project refresh can arrive without a
			// streamed-message revision; ps.sync.Update deduplicates unchanged
			// threads so re-checking costs zero wire bytes.
			ps.lastRevision = -1
			ps.wasLoading = s.loading
			if ps.read != nil && ps.read.Status != "" {
				ps.read, ps.fetched = nil, false
			}
		}
		if s.t.Found && s.t.Thread.ID != ps.sub {
			ps.sub, ps.subscription.Thread = s.t.Thread.ID, s.t.Thread.ID
			ps.lastRevision, ps.read, ps.fetched, ps.sync = -1, nil, false, nil
		}
		// Delegated tasks progress without changing the conversation itself.
		if ps.sub != 0 && (s.revision != ps.lastRevision || s.tasksRev != ps.lastTaskRevision) {
			ps.lastRevision, ps.lastTaskRevision = s.revision, s.tasksRev
			t := s.t.Thread
			switch {
			case !s.t.Found:
				t = model.Thread{ID: ps.sub, ServerID: ps.subscription.ServerID, Agent: ps.subscription.Agent, Status: "Conversation is no longer on the desktop"}
				if s.loading {
					t.Loading, t.Status = true, "Loading conversation…"
				}
			case phoneserver.HasHistory(t) || t.Loading:
				// The desktop's own copy is live; prefer it.
			case ps.read != nil:
				t.Messages, t.HistoryLoaded, t.Status = ps.read.Messages, true, ps.read.Status
			case !ps.fetched:
				ps.fetched = true
				messages, status := readOnlyHistory(ctx, s.t)
				ps.read = &model.Thread{Messages: messages, Status: status}
				t.Messages, t.HistoryLoaded, t.Status = messages, true, status
				// Read again next poll, should the desktop change meanwhile.
				ps.lastRevision = -1
			}
			if ps.sync == nil {
				ps.sync = phoneserver.NewThreadSync(nil)
			}
			ps.sync.SetCwd(s.t.cwd)
			if d, changed := ps.sync.Update(delegationTimeline(t, s.from, s.tasks)); changed {
				activeRemoteFiles.set(c, ps, ps.sync.Files())
				if data, err := json.Marshal(d); err == nil {
					if !send(remote.Frame{Type: "thread", Thread: ps.sub, Data: data}) {
						return
					}
				}
			}
		}
		if voiceToken != "" && (s.desktopVoice.Active || len(ps.lastDesktopVoice) > 0) {
			if data, err := json.Marshal(s.desktopVoice); err == nil && !bytes.Equal(data, ps.lastDesktopVoice) {
				ps.lastDesktopVoice = data
				if !send(remote.Frame{Type: "desktop-voice", Data: data}) {
					return
				}
			}
		}
		if ps.pending != nil {
			pending := ps.pending
			res, ok := async.OnMain(ctx, c.Dispatch, func() phoneSendResult {
				res := pending.Send(c)
				if res.Thread != 0 || res.Err != "" {
					c.phoneReceipts.finish(pending.Req.RequestID, res.Thread)
				}
				return res
			})
			if !ok {
				return
			}
			reply := remote.Frame{Type: "sent", RequestID: pending.Req.RequestID, Thread: res.Thread, Error: res.Err}
			if res.Thread == 0 && res.Err == "" && time.Now().After(ps.pending.until) {
				c.phoneReceipts.finish(pending.Req.RequestID, 0)
				reply.Error = "Desktop is not ready. Try again shortly."
			}
			if res.Thread != 0 || reply.Error != "" {
				ps.pending = nil
				if !send(reply) {
					return
				}
			}
		}
		if ps.cmdWant != "" {
			project := ps.cmdWant
			k, ok := async.OnMain(ctx, c.Dispatch, func() agent.CommandCatalog { return c.BackendFor(ps.cmdAgent).Commands(project, true) })
			if !ok {
				return
			}
			if k.Known {
				ps.cmdWant = ""
				data, _ := json.Marshal(phoneproto.Commands{Agent: ps.cmdAgent, Project: project, Commands: k.PhoneChoices})
				if !send(remote.Frame{Type: "commands", Data: data}) {
					return
				}
			}
		}
		if time.Since(time.Unix(0, lastSent.Load())) > phonePingInterval {
			if !sendRaw(remote.Frame{Type: "ping"}) {
				return
			}
		}
		// Adapt snapshot coalescing cadence when weak-network backpressure slows writes.
		desiredPoll := phonePollInterval
		if lw, ok := conn.(interface{ LastWriteLatency() time.Duration }); ok {
			switch d := lw.LastWriteLatency(); {
			case d >= 250*time.Millisecond:
				desiredPoll = 1200 * time.Millisecond
			case d >= 80*time.Millisecond:
				desiredPoll = 750 * time.Millisecond
			}
		}
		if desiredPoll != currentPoll {
			currentPoll = desiredPoll
			ticker.Reset(currentPoll)
		}
		select {
		case <-ctx.Done():
			return
		case r, ok := <-requests:
			if !ok || !handleRequest(r) {
				return
			}
		case <-ticker.C:
		}
	}
}

func (c *Controller) phoneThreadSnapshot(t model.Thread, cwd string) phoneThread {
	p := phoneThread{Thread: t, Found: true, cwd: cwd, client: c.Client}
	switch model.ThreadAgent(t) {
	case catalog.Codex:
		p.client = c.codexClientForProfile(model.ThreadProfileID(t))
	case catalog.Antigravity:
		st := c.antigravityStateForProfile(model.ThreadProfileID(t))
		p.agyBinary = st.Binary
		p.agyEnv = append([]string(nil), st.Env...)
	case catalog.Claude:
		p.claudeConfigDir = c.claudeConfigDirForProfile(model.ThreadProfileID(t))
	case catalog.Pi:
		p.piConfigDir = c.piSnapshotForProfile(model.ThreadProfileID(t)).ConfigDir
	}
	return p
}

// readOnlyHistory reads or replays history without sending new input or
// taking ownership of a conversation from another desktop.
func readOnlyHistory(ctx context.Context, t phoneThread) ([]model.Message, string) {
	th := t.Thread
	var messages []model.Message
	var err error
	if th.AgentDevice.ID != "" {
		var interrupted bool
		messages, interrupted, err = history.LoadPaired(th)
		if interrupted {
			for i := range messages {
				if messages[i].Role == "tool" && messages[i].Status == "inProgress" {
					messages[i].Status = "interrupted"
				}
			}
		}
	} else if th.Agent == "claude-code" {
		if path := transcript.FindIn(t.claudeConfigDir, t.cwd, th.ServerID); path != "" {
			messages, err = transcript.Parse(path)
		}
		if len(messages) == 0 {
			var stored model.Thread
			data, rerr := os.ReadFile(claude.HistoryPathFor(model.ThreadProfileID(th), th.ServerID))
			if rerr == nil {
				rerr = json.Unmarshal(data, &stored)
			}
			if rerr == nil {
				messages, err = stored.Messages, nil
			} else if err == nil {
				err = rerr
			}
		}
	} else if th.Agent == catalog.Antigravity {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		messages, err = antigravity.HistoryWithEnv(cctx, t.agyBinary, t.cwd, model.ThreadProfileID(th), th.ServerID, t.agyEnv)
	} else if th.Agent == "pi" {
		// Pi conversations are kept by Miya and pi; Codex never saw them.
		if messages, err = piagent.HistoryIn(model.ThreadProfileID(th), t.piConfigDir, t.cwd, th.ServerID); err == nil {
			for i := range messages {
				if messages[i].Status == "inProgress" {
					messages[i].Status = "interrupted"
				}
			}
		}
	} else if t.client == nil || th.ServerID == "" {
		return nil, "Desktop is connecting to Codex…"
	} else {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var result codex.ThreadResponse
		err = t.client.Call(cctx, "thread/read", map[string]any{"threadId": th.ServerID, "includeTurns": true}, &result)
		if err == nil {
			messages = codexprojection.HistoryMessages(result.Thread)
		}
	}
	if err != nil && len(messages) == 0 {
		return nil, "Unable to read conversation: " + err.Error()
	}
	for i := range messages {
		messages[i].ID = i + 1
		if messages[i].Role == "user" {
			own, _ := model.SplitReferenceContext(messages[i].Content)
			messages[i].Parts = model.MessageParts(own)
		}
	}
	return messages, ""
}

// phoneHost is the desktop's bridge to phones, in internal/phone/server.
type phoneHost = phoneserver.Pairing

var DesktopPhone *phoneHost

// newPhoneHost restores the bridge if the user left it on, so the phone's
// saved link keeps working across desktop restarts.
func NewPhoneHost(c *Controller, configure ...func(*phoneHost)) *phoneHost {
	p := phoneserver.NewPairing(phoneHostOf{c})
	for _, setup := range configure {
		setup(p)
	}
	uiruntime.OnCleanup(p.Close)
	if phoneserver.LoadEnabled() && !servingRemote {
		p.Start()
	}
	if p.AgentService != nil && phoneserver.LoadAgentsEnabled() {
		p.Do("agent-start")
	}
	return p
}

// phoneHostOf is a controller as the phone bridge's phoneserver.Host.
type phoneHostOf struct{ c *Controller }

func (h phoneHostOf) Serve(ctx context.Context, conn *remote.Conn) { h.c.ServePhone(ctx, conn) }

func (h phoneHostOf) ServeUDP(conn net.Conn) { h.c.ServeDesktopUDP(conn) }

func (h phoneHostOf) Files() http.Handler { return h.c.FileServer() }

func (h phoneHostOf) AllowRemoteFile(path string) bool { return h.c.AllowRemoteFile(path) }

func (h phoneHostOf) Dispatch(f func()) { h.c.Dispatch(f) }

func (h phoneHostOf) RunOnMain(f func()) { uiruntime.RunOnMain(f) }

func (h phoneHostOf) Invalidate() { uiruntime.Invalidate() }

type syncedRemoteFiles struct {
	mu       sync.RWMutex
	sessions map[*Controller]map[*phoneSession]map[string]struct{}
}

var activeRemoteFiles = syncedRemoteFiles{
	sessions: make(map[*Controller]map[*phoneSession]map[string]struct{}),
}

func (r *syncedRemoteFiles) set(c *Controller, ps *phoneSession, paths []string) {
	resolved := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		if canon := canonicalRemoteFilePath(p); canon != "" {
			resolved[canon] = struct{}{}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(resolved) == 0 {
		if bySession := r.sessions[c]; bySession != nil {
			delete(bySession, ps)
			if len(bySession) == 0 {
				delete(r.sessions, c)
			}
		}
		return
	}
	bySession := r.sessions[c]
	if bySession == nil {
		bySession = make(map[*phoneSession]map[string]struct{})
		r.sessions[c] = bySession
	}
	bySession[ps] = resolved
}

func (r *syncedRemoteFiles) remove(c *Controller, ps *phoneSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if bySession := r.sessions[c]; bySession != nil {
		delete(bySession, ps)
		if len(bySession) == 0 {
			delete(r.sessions, c)
		}
	}
}

func (r *syncedRemoteFiles) contains(c *Controller, resolved string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, files := range r.sessions[c] {
		if _, ok := files[resolved]; ok {
			return true
		}
	}
	return false
}

func canonicalRemoteFilePath(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil && filepath.IsAbs(resolved) {
		return filepath.Clean(resolved)
	}
	return cleaned
}

func pathWithinDir(resolved, dir string) bool {
	if dir == "" || !filepath.IsAbs(dir) {
		return false
	}
	root, err := filepath.EvalSymlinks(filepath.Clean(dir))
	if err != nil {
		root = filepath.Clean(dir)
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// AllowRemoteFile authorizes a canonical desktop file path for RemoteFileEndpoint
// if it resides within any registered workspace directory (symlink-safe) or is
// explicitly referenced as a file/image link in active/synced conversations.
func (c *Controller) AllowRemoteFile(resolved string) bool {
	if c == nil || resolved == "" || !filepath.IsAbs(resolved) {
		return false
	}
	resolved = filepath.Clean(resolved)
	if activeRemoteFiles.contains(c, resolved) {
		return true
	}
	type threadMessages struct {
		cwd      string
		messages []model.Message
	}
	type accessSnapshot struct {
		roots   []string
		threads []threadMessages
	}
	collect := func() accessSnapshot {
		var snap accessSnapshot
		seenRoot := make(map[string]bool)
		addRoot := func(dir string) {
			if dir != "" && !seenRoot[dir] {
				seenRoot[dir] = true
				snap.roots = append(snap.roots, dir)
			}
		}
		addRoot(c.Cwd)
		for _, p := range c.Projects() {
			addRoot(p.Path)
		}
		for _, b := range c.BotViews() {
			addRoot(b.HomePath)
		}
		addThreads := func(cwd string, list []model.Thread) {
			for _, t := range list {
				if len(t.Messages) > 0 {
					snap.threads = append(snap.threads, threadMessages{cwd: cwd, messages: t.Messages})
				}
			}
		}
		addThreads(c.Cwd, c.Threads())
		for dir, list := range c.ProjectCache {
			if dir == c.Cwd {
				continue
			}
			addThreads(dir, list)
		}
		return snap
	}
	parent := c.Ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	snap, ok := async.OnMain(ctx, c.Dispatch, collect)
	if !ok {
		return false
	}
	for _, root := range snap.roots {
		if pathWithinDir(resolved, root) {
			return true
		}
	}
	for _, th := range snap.threads {
		for _, m := range th.messages {
			for _, candidate := range phoneserver.MessageRemoteFiles(th.cwd, m) {
				if canonicalRemoteFilePath(candidate) == resolved {
					return true
				}
			}
		}
	}
	return false
}

type PhoneSendReq struct {
	Req              remote.Request
	paths            []string
	until            time.Time
	OwnershipChecked bool
}

// A read-only marker describes a previous resume attempt. Recheck it once per
// user send, without sending the message until the backend grants ownership.
func (p *PhoneSendReq) Send(c *Controller) phoneSendResult {
	if !p.OwnershipChecked && c.Ready() {
		target := c.PhoneThreadFor(p.Req)
		if target.Found && target.Thread.ReadOnly && !target.Thread.Loading && !target.Thread.Busy && model.ThreadAgent(target.Thread) == appmodel.AgentCodex && c.codexClientForProfile(model.ThreadProfileID(target.Thread)) != nil {
			p.OwnershipChecked = true
			c.Resume(target.Thread, nil)
			return phoneSendResult{}
		}
	}
	return c.PhoneSend(p.Req, p.paths)
}

// phoneSendResult is the conversation that took a message, or why it was
// refused; neither means it waits for the desktop to be ready.
type phoneSendResult struct {
	Thread int
	Err    string
}

// phoneSend sends a phone's message. A conversation of another project
// first makes that project the desktop's, and the message waits for its
// agent to connect; the phone retries until it is sent.
func (c *Controller) PhoneSend(r remote.Request, paths []string) phoneSendResult {
	text := strings.TrimSpace(r.Text)
	if text == "" && len(paths) == 0 {
		return phoneSendResult{Err: "Message is empty"}
	}
	project := r.Project
	if r.Thread != 0 || r.ServerID != "" {
		resolved := c.PhoneThreadFor(r)
		// A profile switch names the destination agent, but still carries
		// the original session and workspace. A recycled number alone must
		// never redirect a delayed phone message to another conversation.
		if !resolved.Found && r.Thread != 0 && r.ServerID != "" && (r.Agent != "" || r.ProfileID != "") {
			cur := c.phoneThread(r.Thread)
			if cur.Found && cur.Thread.ServerID == r.ServerID && (r.Project == "" || cur.cwd == r.Project) {
				resolved = cur
			}
		}
		if !resolved.Found {
			if c.Connecting || !c.Ready() || c.HistoryStatus() == "Loading conversations…" {
				return phoneSendResult{}
			}
			return phoneSendResult{Err: "Conversation is no longer on the desktop"}
		}
		project = resolved.cwd
		// An existing Bot chat already has a workspace. Submitting by
		// thread keeps it there without switching the desktop's project.
		_, botChat := c.BotForPath(project)
		if project == c.Cwd || botChat {
			t := resolved.Thread
			switch {
			case t.Loading:
				return phoneSendResult{}
			case t.ReadOnly:
				return phoneSendResult{Err: "Another Codex process is using this conversation. Read-only access."}
			}
			if t.AgentDevice.ID != "" {
				if len(paths) > 0 {
					return phoneSendResult{Err: tr("Paired agents can only read text files inside the selected project")}
				}
				req := model.SendRequest{
					ThreadID:    t.ID,
					Agent:       t.Agent,
					ProfileID:   t.ProfileID,
					AgentDevice: t.AgentDevice,
					Project:     project,
					Text:        r.Text,
					Policy:      "on-request",
				}
				if r.Options != nil {
					req.Model, req.Effort, req.ExplicitSettings = r.Options.Model, r.Options.Effort, true
				}
				id := c.Submit(req)
				if id != 0 && c.LastSubmitError == "" {
					c.notePhoneOriginatedThread(id)
				}
				return phoneSendResult{Thread: id, Err: c.LastSubmitError}
			}
			targetAgent := strings.TrimSpace(r.Agent)
			if targetAgent == "" {
				targetAgent = model.ThreadAgent(t)
			}
			targetProfile := strings.TrimSpace(r.ProfileID)
			if targetProfile == "" && targetAgent == model.ThreadAgent(t) {
				targetProfile = model.ThreadProfileID(t)
			}
			r.ProfileID = targetProfile
			req, err := c.PhoneSendRequest(r, paths, targetAgent)
			if err != nil {
				return phoneSendResult{Err: err.Error()}
			}
			req.ThreadID = t.ID
			req.Agent = targetAgent
			req.ProfileID = targetProfile
			if req.ExplicitSettings && req.Policy != "" {
				c.Update(t.ID, func(th *model.Thread) { th.PermissionPolicy = req.Policy })
			}
			id := c.Submit(req)
			if id != 0 && c.LastSubmitError == "" {
				c.notePhoneOriginatedThread(id)
			}
			return phoneSendResult{Thread: id, Err: c.LastSubmitError}
		}
	}
	if project != "" && project != c.Cwd {
		if err := c.ChangeWorkspace(project); err != nil {
			return phoneSendResult{Err: "Unable to switch to this project: " + err.Error()}
		}
		return phoneSendResult{}
	}
	if r.Thread != 0 {
		// The project's conversations are loading; try again shortly.
		return phoneSendResult{}
	}
	if deviceID := strings.TrimSpace(r.AgentDeviceID); deviceID != "" {
		if len(paths) > 0 {
			return phoneSendResult{Err: tr("Paired agents can only read text files inside the selected project")}
		}
		w, ok := c.pairedWorkspaceByID(deviceID)
		if !ok {
			return phoneSendResult{Err: tr("The agent computer is no longer paired. Check your workspaces.")}
		}
		d := model.AgentDevice{
			ID:          w.ID,
			Name:        w.Name,
			ProfileID:   strings.TrimSpace(r.ProfileID),
			ProfileName: strings.TrimSpace(r.AgentProfileName),
		}
		req := model.SendRequest{
			Agent:       strings.TrimSpace(r.Agent),
			AgentDevice: d,
			Project:     c.Cwd,
			Text:        r.Text,
			Policy:      "on-request",
		}
		if r.Options != nil {
			req.Model, req.Effort, req.ExplicitSettings = r.Options.Model, r.Options.Effort, true
		}
		id := c.Submit(req)
		if id != 0 && c.LastSubmitError == "" {
			c.notePhoneOriginatedThread(id)
		}
		return phoneSendResult{Thread: id, Err: c.LastSubmitError}
	}
	agent := r.Agent
	profileID := strings.TrimSpace(r.ProfileID)
	if profileID != "" && len(c.Profiles.Profiles) > 0 {
		p, ok := c.Profiles.Find(profileID)
		if !ok {
			return phoneSendResult{Err: fmt.Sprintf("Profile %q not found", profileID)}
		}
		if _, err := c.BackendForProfile(profileID); err != nil {
			return phoneSendResult{Err: err.Error()}
		}
		if agent != "" && model.NormalizeAgentID(agent) != p.Agent {
			return phoneSendResult{Err: fmt.Sprintf("Profile %q does not belong to agent %s", profileID, agent)}
		}
		agent = p.Agent
	}
	if agent == "" {
		agent = c.newConversationAgent()
	}
	if profileID == "" && (agent == "" || model.RegisteredBackend(agent)) && !c.agentAvailable(agent) {
		return phoneSendResult{Err: tr("Sign in to an agent")}
	}
	req, err := c.PhoneSendRequest(r, paths, agent)
	if err != nil {
		return phoneSendResult{Err: err.Error()}
	}
	if profileID != "" {
		req.ProfileID = profileID
	} else if len(c.Profiles.Profiles) > 0 && agent != "" {
		req.ProfileID = c.DefaultProfileID(agent)
	}
	id := c.Submit(req)
	if id != 0 && c.LastSubmitError == "" {
		c.notePhoneOriginatedThread(id)
	}
	return phoneSendResult{Thread: id, Err: c.LastSubmitError}
}
