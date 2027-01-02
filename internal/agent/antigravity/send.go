package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/antigravity/native"
	"miya/internal/agent/cli"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/async"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	chattext "miya/internal/chat/text"
	dg "miya/internal/delegation"
	"miya/internal/textutil"
)

// Run holds the active turn on the workspace executor. The worker owns the
// subprocess; only cancellation and prompt signals cross goroutines.
type Run struct {
	ctx           context.Context
	cancel        context.CancelFunc
	epoch         string
	permission    string
	client        *native.Client
	sessionID     string
	streaming     bool
	stopping      bool
	stopTimer     *time.Timer
	promptWritten chan struct{}
	lastWrite     chan struct{}
	lastReply     chan struct{}
	binary        string
	inlineImages  bool
	pending       int
	result        promptResult
	done          chan struct{}
	approvals     map[string]pendingApproval
	projection    projection
	firstMessage  int
	finalChunks   chan time.Duration
	pastReplies   map[string]bool
}

type promptResult struct {
	reason string
	err    error
}

// agy can return end_turn for the previous prompt as soon as it receives
// a steer. Only the last outstanding reply releases the ACP session.
func (run *Run) promptDone(reason string, err error) {
	if run.result.err == nil && (run.result.reason == "" || run.result.reason == "end_turn") {
		run.result = promptResult{reason, err}
	}
	run.pending--
	if run.pending == 0 {
		run.streaming = false
		run.noteReply()
		close(run.done)
	}
}

func (run *Run) promptSent() bool {
	select {
	case <-run.promptWritten:
		return true
	default:
		return false
	}
}

func (b *Adapter) userMessage(t model.Thread, req model.SendRequest, epoch string, now int64) model.Message {
	id := b.host.NextID()
	memoryID := b.host.Memories().BeginTurn(t, req, id)
	shown, images := msgfmt.AttachmentDisplay(req.Text, req.Attachments)
	return model.Message{ID: id, Role: "user", Content: shown, Images: images,
		Attachments: append([]string(nil), req.Attachments...), From: req.From, ClientSendID: req.ClientSendID, Parts: req.Parts, SentAtMs: now,
		MemoryTurnID: memoryID, MemoryControl: req.MemoryControl || req.KeepSessionSettings, TurnID: epoch}
}

func (b *Adapter) Send(req model.SendRequest) int {
	c := b.host
	t := c.ThreadWithID(req.ThreadID)
	if t.ID != 0 && !t.HistoryLoaded {
		if req.ExecutionID != "" {
			return 0
		}
		id := c.Enqueue(t.ID, req)
		b.Open(t)
		return id
	}
	snap := c.State()
	if t.ID == 0 && !snap.Enabled {
		return 0
	}
	if snap.Binary == "" {
		c.SetStatus(snap.Problem)
		return 0
	}
	cwd := c.Cwd()
	if t.ID != 0 {
		cwd = c.ThreadWorkspace(t.ID)
	} else {
		if req.Project != "" {
			cwd = req.Project
		}
		t = model.Thread{ID: c.NextID(), Agent: b.ID(), ProfileID: textutil.FirstNonEmpty(req.ProfileID, snap.ProfileID), Title: msgfmt.ConversationTitle("", chattext.PromptTitle(req.Text), ""),
			Project: filepath.Base(cwd), Loaded: true, HistoryLoaded: true}
		c.AddThread(cwd, t)
	}
	if req.KeepSessionSettings {
		req.Model, req.Effort = t.LaunchModel, t.LaunchEffort
	}
	permission := agentpolicy.Normalize(req.Policy)
	ctx, cancel := context.WithCancel(c.Context())
	epoch := textutil.NewID()
	run := &Run{ctx: ctx, cancel: cancel, epoch: epoch, permission: permission, promptWritten: make(chan struct{}),
		approvals: make(map[string]pendingApproval), projection: projection{prefix: epoch}, firstMessage: len(t.Messages)}
	if strings.HasPrefix(req.ExecutionID, "task-") {
		run.finalChunks = make(chan time.Duration, 1)
	}
	c.SetRun(t.ID, run)
	executionEpoch := c.ReserveExecutionEpoch(req.ExecutionID, epoch)
	t.MemoryEpoch++
	now := time.Now().UnixMilli()
	message := b.userMessage(t, req, epoch, now)
	c.Update(t.ID, func(t *model.Thread) {
		msgfmt.ResetTurnOutput(t)
		t.ExecutionID, t.TurnID = req.ExecutionID, epoch
		t.PermissionPolicy, t.MemoryEpoch = permission, t.MemoryEpoch+1
		t.StartedAtMs, t.CompletedAtMs = now, 0
		t.Busy, t.StopRequested = true, false
		t.LastActivityAt, t.LastOutputAtMs = now, now
		t.Status = tr("Starting…")
		t.Messages = append(t.Messages, message)
	})
	go b.execute(run, t, cwd, snap.Binary, append([]string(nil), snap.Env...), executionEpoch, req)
	return t.ID
}

func (b *Adapter) execute(run *Run, t model.Thread, cwd, binary string, env []string, executionEpoch string, req model.SendRequest) {
	reason, err := b.prompt(run, t, cwd, binary, env, executionEpoch, req)
	run.cancel()
	b.host.Dispatch(func() { b.finish(run, t.ID, req, reason, err) })
}

func (b *Adapter) prompt(run *Run, t model.Thread, cwd, binary string, env []string, executionEpoch string, req model.SendRequest) (string, error) {
	c := b.host
	ctx, cancel := context.WithTimeout(run.ctx, 30*time.Second)
	defer cancel()
	stopStartup := context.AfterFunc(ctx, run.cancel)
	defer stopStartup()
	client, err := native.StartWithEnv(run.ctx, binary, cwd, env, b.handler(run, t.ID, cwd))
	if err != nil {
		return "", err
	}
	defer client.Stop()
	caps, err := client.Initialize(ctx)
	if err != nil {
		return "", err
	}
	params, err := sessionParams(caps, binary, cwd, t.ServerID, nil, true)
	if err != nil {
		return "", err
	}
	s, err := openPromptSession(ctx, client, caps, params, t.Messages, &req)
	if err != nil {
		return "", err
	}
	defer closeSession(client, caps, s.ID)
	models := modelOptions(s)
	ref, ok := async.OnMain(ctx, c.Dispatch, func() string {
		if c.Run(t.ID) != run || run.stopping || ctx.Err() != nil {
			return ""
		}
		run.client, run.sessionID = client, s.ID
		if caps.SupportsMessageFork() {
			run.projection.sessionID = s.ID
			run.rememberHistory(t.Messages)
		}
		c.Update(t.ID, func(t *model.Thread) { t.ServerID, t.Resumed = s.ID, true })
		if len(models) > 0 {
			c.MergeMetadata(cwd, agent.SessionMetadata{Models: models})
		}
		c.NoteRuntime(c.ThreadWithID(t.ID))
		return c.ThreadRef(model.Thread{Agent: b.ID(), ProfileID: t.ProfileID, ServerID: s.ID}).URL()
	})
	if !ok || ctx.Err() != nil {
		return "", context.Canceled
	}
	// Read and Edit are unattended. Set the native mode before any input;
	// a failed mode change must not fall through to another permission level.
	if err := client.SetConfig(ctx, &s, "mode", permissionMode(run.permission)); err != nil {
		return "", err
	}
	if err := client.SetConfig(ctx, &s, "model", req.Model); err != nil {
		return "", err
	}
	effort, err := client.SetThoughtLevel(ctx, &s, req.Effort)
	if err != nil {
		return "", err
	}
	if req.ExecutionID != "" {
		if err := c.BindExecution(ctx, req.ExecutionID, ref, executionEpoch); err != nil {
			return "", err
		}
	}
	mem := c.Memories().PrepareInput(t, req, cwd, ref)
	input, err := promptInput(binary, composer.CollaborationTaggedInput(mem.Text(req.Text), req.Parts), req.Attachments, caps.Prompt.Image)
	if err != nil {
		mem.Finish(false)
		return "", err
	}
	started, ok := async.OnMain(ctx, c.Dispatch, func() bool {
		if c.Run(t.ID) != run || run.stopping || ctx.Err() != nil {
			return false
		}
		if run.finalChunks != nil {
			// Check durable cancellation before writing delegated input.
			c.ManagedStarted(t.ID)
		}
		if c.ThreadWithID(t.ID).StopRequested {
			return false
		}
		run.binary, run.inlineImages = binary, caps.Prompt.Image
		run.lastWrite, run.done = run.promptWritten, make(chan struct{})
		run.streaming, run.pending = true, 1
		c.Update(t.ID, func(t *model.Thread) {
			t.LaunchModel = textutil.FirstNonEmpty(s.Config("model").CurrentValue, req.Model, s.Models.Current)
			t.LaunchEffort = effort
			t.Status = tr("Antigravity is running…")
		})
		return true
	})
	if !ok || !started {
		mem.Finish(false)
		return "", context.Canceled
	}
	stopStartup()
	cancel()
	reason, err := client.Prompt(run.ctx, s.ID, input, func() {
		close(run.promptWritten)
		// A notification must not be acknowledged before its input is written.
		if req.ExecutionID != "" && run.finalChunks == nil {
			c.Dispatch(func() {
				if c.Run(t.ID) == run && c.ThreadWithID(t.ID).ExecutionID == req.ExecutionID {
					c.ManagedStarted(t.ID)
				}
			})
		}
	})
	mem.Finish(run.promptSent())
	c.Dispatch(func() { run.promptDone(reason, err) })
	select {
	case <-run.done:
		if err := run.drainReply(); err != nil {
			return run.result.reason, err
		}
		return run.result.reason, run.result.err
	case <-run.ctx.Done():
		return "", run.ctx.Err()
	}
}

func (b *Adapter) handler(run *Run, threadID int, cwd string) native.Handler {
	return func(client *native.Client, method string, id, params json.RawMessage) {
		if len(id) != 0 {
			if method == "elicitation/create" {
				var form elicitation
				if json.Unmarshal(params, &form) != nil || form.Mode != "form" || form.SessionID == "" {
					_ = client.Reject(id, -32602, "Unsupported elicitation")
					return
				}
				b.host.Dispatch(func() { b.elicit(run, client, threadID, id, form) })
				return
			}
			if method != "session/request_permission" {
				_ = client.Reject(id, -32601, "Unsupported client method")
				return
			}
			var p native.Permission
			if err := json.Unmarshal(params, &p); err != nil {
				_ = client.Reject(id, -32602, "Invalid permission request")
				return
			}
			b.host.Dispatch(func() { b.permission(run, client, threadID, cwd, id, p) })
			return
		}
		var e native.Event
		if method != "session/update" || json.Unmarshal(params, &e) != nil {
			return
		}
		b.host.Dispatch(func() {
			c := b.host
			if c.Run(threadID) != run || (run.sessionID != "" && e.SessionID != run.sessionID) {
				return
			}
			switch e.Update.Type {
			case "available_commands_update":
				c.MergeMetadata(cwd, agent.SessionMetadata{Known: true, Commands: commandsOf(e.Update.Commands)})
			case "config_option_update":
				// A native command can change the active turn's configuration.
				if run.streaming {
					now := time.Now().UnixMilli()
					s := native.Session{Configs: e.Update.Configs}
					c.Update(threadID, func(t *model.Thread) {
						t.LastOutputAtMs = now
						if model := s.Config("model").CurrentValue; model != "" {
							t.LaunchModel = model
							t.LaunchEffort = s.Config("thought_level").CurrentValue
						} else if effort := s.Config("thought_level").CurrentValue; effort != "" {
							t.LaunchEffort = effort
						}
					})
				}
			case "user_message_chunk":
				// The user message is already in the transcript.
			case "usage_update":
				if run.streaming {
					now := time.Now().UnixMilli()
					c.Update(threadID, func(t *model.Thread) {
						t.LastOutputAtMs = now
						applyUsageUpdate(t, e.Update)
					})
				}
			case "agent_message_chunk", "agent_thought_chunk", "tool_call", "tool_call_update", "plan":
				if e.Update.Type == "agent_message_chunk" && run.pastReplies[e.Update.MessageID] {
					return
				}
				// A trailing tool/plan update invalidates an earlier progress
				// message too. Only project events, never authorize new work.
				if run.streaming || (run.collectingReply() && client == run.client) {
					now := time.Now().UnixMilli()
					c.Update(threadID, func(t *model.Thread) {
						t.LastOutputAtMs = now
						before := len(t.Messages)
						run.projection.apply(&t.Messages, e.Update, now, c.NextID)
						for i := before; i < len(t.Messages); i++ {
							t.Messages[i].TurnID = run.epoch
						}
					})
					run.noteReply()
				}
			}
		})
	}
}

func (b *Adapter) finish(run *Run, id int, req model.SendRequest, reason string, err error) {
	c := b.host
	unanswered := len(b.takeApprovals(run)) != 0
	if run.stopTimer != nil {
		run.stopTimer.Stop()
	}
	if c.Run(id) != run {
		return
	}
	c.SetRun(id, nil)
	t := c.ThreadWithID(id)
	if t.ID == 0 {
		return
	}
	state, status, itemStatus := dg.Completed, "", "completed"
	if err == nil {
		err = promptError(reason)
	}
	switch {
	case t.StopRequested || run.stopping || reason == "cancelled" || reason == "canceled" || errors.Is(err, context.Canceled) || c.Cancelled(err):
		state, itemStatus = dg.Interrupted, "interrupted"
		if t.StopRequested {
			status = model.StatusStopped
		}
	case err != nil:
		state, status, itemStatus = dg.Failed, err.Error(), "failed"
	}
	sent := run.promptSent()
	var outcome dg.Result
	if strings.HasPrefix(req.ExecutionID, "task-") {
		state, outcome = run.taskOutcome(t, req.ExecutionID, state, status, unanswered)
		if state == dg.Failed {
			status, itemStatus = outcome.Error, "failed"
		}
	}
	start := min(run.firstMessage, len(t.Messages))
	c.Update(id, func(t *model.Thread) {
		// Before prompt submission it is safe to give the user's draft back.
		if !sent && state != dg.Completed {
			t.Messages = t.Messages[:start]
		}
		t.Busy, t.TaskStopping, t.Status = false, false, status
		t.CompletedAtMs = time.Now().UnixMilli()
		if sent || state == dg.Completed {
			t.LastActivityAt = max(t.LastActivityAt, t.CompletedAtMs)
		}
		finishMessages(t.Messages[start:], itemStatus, t.CompletedAtMs)
		if state == dg.Failed {
			t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: "error", Content: status, TurnID: run.epoch})
		}
		if err := saveHistoryFor(textutil.FirstNonEmpty(t.ProfileID, b.host.State().ProfileID), t.ServerID, t.Messages); err != nil && t.Status == "" {
			t.Status = tr("Unable to save Antigravity history: ") + err.Error()
		}
	})
	if !sent && req.ExecutionID == "" {
		c.ReturnDraft(id, req.Text, req.Attachments)
	}
	if state == dg.Completed {
		c.Memories().CompletedTurn(id, run.epoch)
	}
	if !c.FinishPausedDelivery(req.ExecutionID, err) {
		if strings.HasPrefix(req.ExecutionID, "task-") {
			event := dg.Event{State: state, Result: outcome}
			if sent {
				event.Target, event.SessionEpoch = c.ThreadRef(t).URL(), run.epoch
			}
			c.ManagedEvent(req.ExecutionID, event)
		} else if !sent && state != dg.Interrupted {
			c.ManagedEvent(req.ExecutionID, dg.Event{State: dg.Failed, Result: dg.Result{Error: status}})
		} else {
			// ACP returns a stop reason without a native result ID.
			c.ManagedResult(id, state, "")
		}
	}
	c.DrainQueue(id)
}

func promptInput(binary, text string, paths []string, inlineImages bool) ([]native.Content, error) {
	const imageLimit = 20 << 20
	content := []native.Content{{Type: "text", Text: text}}
	for _, path := range paths {
		if inlineImages {
			typ, data, isImage, err := cli.ReadImageAttachment(path, imageLimit)
			if isImage {
				if errors.Is(err, cli.ErrImageTooLarge) {
					return nil, fmt.Errorf(tr("Image is too large: %s"), filepath.Base(path))
				}
				if err != nil {
					return nil, err
				}
				content = append(content, native.Content{Type: "image", MimeType: typ, Data: data})
				continue
			}
		}
		content = append(content, native.Content{Type: "text", Text: "Attached file: " + agentPath(binary, path)})
	}
	return content, nil
}

func permissionMode(policy string) string {
	switch policy {
	case agentpolicy.Read:
		return "plan"
	case agentpolicy.Edit:
		return "accept-edits"
	case "on-failure":
		return "auto"
	default:
		return "default"
	}
}
