package pi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	agentmeta "miya/internal/agent/catalog"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/async"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	chattext "miya/internal/chat/text"
	dg "miya/internal/delegation"
	mcpconfig "miya/internal/mcp/config"
)

func (b Adapter) Send(req model.SendRequest) int {
	c := b.host
	t := c.ThreadWithID(req.ThreadID)
	if t.ID != 0 && !t.HistoryLoaded {
		id := c.Enqueue(t.ID, req)
		b.LoadHistory(t)
		return id
	}
	snap := c.Snapshot()
	if snap.Binary == "" {
		missing := firstOf(snap.Error, tr("pi not found. Install it with npm install -g @mariozechner/pi-coding-agent."))
		c.SetStatus(missing)
		if req.ExecutionID == "" {
			if t.ID != 0 {
				c.ReturnDraft(t.ID, req.Text, req.Attachments)
			}
		} else if !c.FinishPausedDelivery(req.ExecutionID, errors.New(missing)) {
			c.ManagedEvent(req.ExecutionID, dg.Event{State: dg.NeedsAttention, Result: dg.Result{Error: missing}})
		}
		return 0
	}
	cwd := c.Cwd()
	if t.ID != 0 {
		cwd = c.ThreadWorkspace(t.ID)
	} else {
		if req.Project != "" {
			cwd = req.Project
		}
		profileID := req.ProfileID
		if profileID == "" {
			profileID = snap.ProfileID
		}
		t = model.Thread{ID: c.NextID(), Agent: agentmeta.Pi, ProfileID: profileID, PermissionPolicy: req.Policy, Title: msgfmt.ConversationTitle("", chattext.PromptTitle(req.Text), ""), Project: filepath.Base(cwd), Loaded: true, HistoryLoaded: true}
		c.AddThread(cwd, t)
	}
	id := t.ID
	existing := c.Run(id)
	if req.EditBranch != nil && (existing != nil || t.ServerID != "") {
		// An edit is only the first send of an independent conversation.
		return 0
	}
	steering := existing != nil && existing.Streaming()
	if existing == nil {
		t.MemoryEpoch++
		epoch := t.MemoryEpoch
		c.Update(id, func(t *model.Thread) { t.MemoryEpoch = epoch })
	}
	pendingUserID := c.NextID()
	localTurn := c.Memories().BeginTurn(t, req, pendingUserID)
	now := time.Now().UnixMilli()
	c.Update(id, func(t *model.Thread) {
		if !steering {
			msgfmt.ResetTurnOutput(t)
			t.ExecutionID = req.ExecutionID
			if !req.KeepSessionSettings {
				t.LaunchModel, t.LaunchEffort = req.Model, req.Effort
			}
			t.StartedAtMs, t.CompletedAtMs = now, 0
			t.StopRequested = false
		}
		t.Busy = true
		t.LastOutputAtMs, t.LastActivityAt = now, now
		t.Status = tr("Pi is running…")
		shown, images := msgfmt.AttachmentDisplay(req.Text, req.Attachments)
		t.Messages = append(t.Messages, model.Message{ID: pendingUserID, Role: "user", Content: shown, Images: images, Attachments: append([]string(nil), req.Attachments...), Parts: req.Parts, From: req.From, ClientSendID: req.ClientSendID, SentAtMs: now, MemoryTurnID: localTurn, MemoryControl: req.MemoryControl || req.KeepSessionSettings})
	})
	proposedEpoch := "pi:new"
	if existing != nil {
		proposedEpoch = existing.Epoch()
	}
	executionEpoch := c.ReserveExecutionEpoch(req.ExecutionID, proposedEpoch)
	reject := func(err error) {
		c.Dispatch(func() {
			run := c.Run(id)
			c.Update(id, func(t *model.Thread) {
				for i, m := range t.Messages {
					if m.ID == pendingUserID {
						t.Messages = append(t.Messages[:i:i], t.Messages[i+1:]...)
						break
					}
				}
				t.Busy = run != nil && run.Streaming()
				t.Status = err.Error()
				t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: "error", Content: err.Error()})
			})
			if req.ExecutionID == "" {
				c.ReturnDraft(id, req.Text, req.Attachments)
			}
			state := dg.NeedsAttention
			if c.Cancelled(err) {
				state = dg.Interrupted
			}
			if !c.FinishPausedDelivery(req.ExecutionID, err) {
				c.ManagedEvent(req.ExecutionID, dg.Event{State: state, Result: dg.Result{Error: err.Error()}})
			}
		})
	}
	modelID := snap.TurnModel(req.Model)
	thinking := req.Effort
	go func() {
		suffix, images, err := pinative.Input("", req.Attachments)
		if err != nil {
			reject(err)
			return
		}
		ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
		defer cancel()
		run := existing
		serverID := t.ServerID
		if run == nil {
			run, serverID, executionEpoch, err = b.startWithSnapshot(ctx, snap, cwd, t, modelID, thinking, &req, executionEpoch)
			if err != nil {
				reject(err)
				return
			}
		} else if !steering && !req.KeepSessionSettings {
			// The process keeps the previous turn's settings until told.
			if modelID != "" && snap.Provider.Usable() {
				err = run.SetModel(ctx, pinative.ProviderName, modelID)
			}
			if err == nil && thinking != "" {
				err = run.SetThinking(ctx, thinking)
			}
		}
		if err == nil && req.ExecutionID != "" {
			err = c.BindExecution(ctx, req.ExecutionID, c.ThreadRef(model.Thread{Agent: agentmeta.Pi, ProfileID: t.ProfileID, ServerID: serverID}).URL(), executionEpoch)
		}
		if err != nil {
			reject(err)
			return
		}
		// Only a fresh session needs the prior messages in its turn note.
		mem := c.Memories().PrepareInput(t, req, cwd, c.ThreadRef(t).URL())
		text := composer.CollaborationTaggedInput(mem.Text(req.Text), req.Parts)
		err = run.Prompt(ctx, text+suffix, images)
		mem.Finish(err == nil)
		if err != nil {
			reject(err)
		}
	}()
	return id
}

// start launches pi for a conversation and learns its session before the
// first prompt, so the conversation can be addressed while the turn runs.
// A nil request resumes an existing session for a failed-turn retry.
func (b Adapter) start(ctx context.Context, cwd string, t model.Thread, modelID, thinking string, req *model.SendRequest) (*pinative.Client, string, error) {
	snap, ok := async.OnMain(ctx, b.host.Dispatch, b.host.Snapshot)
	if !ok {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		return nil, "", context.Canceled
	}
	run, serverID, _, err := b.startWithSnapshot(ctx, snap, cwd, t, modelID, thinking, req, "")
	return run, serverID, err
}

func (b Adapter) startWithSnapshot(ctx context.Context, snap State, cwd string, t model.Thread, modelID, thinking string, req *model.SendRequest, executionEpoch string) (*pinative.Client, string, string, error) {
	c := b.host
	id := t.ID
	opts := pinative.Options{Dialogs: true, Binary: snap.Binary, Args: snap.Args, Env: snap.Env, Cwd: cwd, Provider: snap.Provider, Models: providerModels(snap), Thinking: thinking}
	if servers := mcpconfig.ACPServers(cwd); len(servers) > 0 {
		launch, _ := json.Marshal(servers[0])
		opts.Env = append(append([]string(nil), opts.Env...), "MIYA_PI_UI_SERVER="+string(launch))
	}
	if snap.Provider.Usable() {
		ext, err := pinative.EnsureExtension()
		if err != nil {
			return nil, "", "", err
		}
		opts.Extension, opts.Model = ext, modelID
	} else {
		opts.Model = modelID
	}
	profileID := firstOf(t.ProfileID, snap.ProfileID)
	branching := req != nil && req.EditBranch != nil
	if branching && req.EditBranch.PromptIndex > 0 {
		rec, err := pinative.LoadRecordFor(profileID, req.EditBranch.SessionID)
		if err == nil {
			if stat, err := os.Stat(rec.SessionFile); err == nil && stat.Mode().IsRegular() {
				opts.SessionFile = rec.SessionFile
			}
		}
	} else if t.ServerID != "" {
		if rec, err := pinative.LoadRecordFor(profileID, t.ServerID); err == nil {
			opts.SessionFile = rec.SessionFile
		}
		if opts.SessionFile == "" {
			opts.SessionFile = findSessionFileFor(profileID, snap.ConfigDir, cwd, t.ServerID)
		}
	}
	var run *pinative.Client
	started := make(chan struct{})
	ready := make(chan struct{})
	closeReady := sync.OnceFunc(func() { close(ready) })
	defer closeReady()
	run, err := pinative.Start(c.Context(), opts, func(e pinative.Event) {
		// Never block pinative.Client's stdout reader on registration: startup
		// RPCs (get_state, fork) share the same stdout stream, so blocking here
		// on <-ready would deadlock if any event arrives before get_state replies.
		<-started
		c.Dispatch(func() {
			if c.Run(id) == run && c.ThreadWorkspace(id) == cwd {
				b.Handle(id, e)
			} else if e.Dialog != nil {
				go run.ReplyDialog(e.Dialog.ID, nil)
			}
		})
	}, func(err error) {
		<-ready
		c.Dispatch(func() {
			if c.Run(id) == run {
				b.Finish(id, run, err)
			}
		})
	})
	close(started)
	if err != nil {
		return nil, "", "", err
	}
	state, err := run.State(ctx)
	// Never bind a fresh session in place of a missing rewind target.
	if err == nil && req == nil && state.SessionID != t.ServerID {
		err = errors.New(tr("Original message for retry not found"))
	}
	if err == nil && branching {
		state, err = startEditBranch(ctx, run, req, state, opts.SessionFile)
	}
	if err != nil {
		closeReady()
		go run.Stop()
		select {
		case <-run.Done():
		case <-time.After(time.Second):
		}
		return nil, "", "", err
	}
	type registration struct {
		ok             bool
		executionEpoch string
	}
	reg, ok := async.OnMain(ctx, c.Dispatch, func() registration {
		if c.ThreadWithID(id).ID == 0 || c.ThreadWorkspace(id) != cwd || c.ThreadWithID(id).StopRequested {
			return registration{}
		}
		c.SetRun(id, run)
		c.Update(id, func(t *model.Thread) {
			t.ServerID, t.Resumed = state.SessionID, true
			if state.Model != nil {
				t.LaunchModel = state.Model.ID
			}
			pinative.SaveRecordFor(firstOf(t.ProfileID, profileID), *t, state.SessionFile)
		})
		c.NoteRuntime(c.ThreadWithID(id))
		epoch := executionEpoch
		if req != nil && req.ExecutionID != "" && epoch == "pi:new" {
			epoch = c.ReserveExecutionEpoch(req.ExecutionID, run.Epoch())
		}
		return registration{ok: true, executionEpoch: epoch}
	})
	closeReady()
	if !ok || !reg.ok {
		go run.Stop()
		if !ok && ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		return nil, "", "", context.Canceled
	}
	return run, state.SessionID, reg.executionEpoch, nil
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
