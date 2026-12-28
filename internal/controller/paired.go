package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	agentpolicy "miya/internal/agent/policy"
	"miya/internal/async"
	"miya/internal/chat/history"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/interaction"
	"miya/internal/mcp/workspace"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/textutil"
)

// A run owns exactly one project handle and one agent connection. Neither
// side follows the window's selection after accepting the first prompt.
type pairedRun struct {
	c                     *Controller
	id                    int
	turnID, cwd, deviceID string
	project               *workspace.Project
	ctx                   context.Context
	cancel                context.CancelFunc
	approval              json.RawMessage // executor only
	historyFailed         bool            // executor only
	textMu                sync.Mutex
	text                  strings.Builder
}

func (c *Controller) pairedError(message string) int {
	c.LastSubmitError = message
	if c.SetStatus != nil {
		c.SetStatus(message)
	}
	return 0
}

func (c *Controller) openPaired(t model.Thread) bool {
	if t.HistoryLoaded {
		return true
	}
	messages, interrupted, err := history.LoadPaired(t)
	if err != nil {
		c.Update(t.ID, func(t *model.Thread) {
			t.Status = tr("Could not load the local history for this paired conversation")
			t.Loading = false
		})
		return false
	}
	for i := range messages {
		messages[i].ID = c.NextID()
		if interrupted && messages[i].Role == "tool" && messages[i].Status == "inProgress" {
			messages[i].Status = "interrupted"
		}
	}
	c.Update(t.ID, func(t *model.Thread) {
		t.Messages = messages
		t.Loaded, t.HistoryLoaded, t.Loading, t.Status = true, true, false, ""
		if interrupted {
			t.Status = tr("The previous paired turn was interrupted")
			t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: "error", Status: "failed", Content: t.Status})
		}
	})
	return true
}

func pairedWorkspace(id string) (workspaces.Workspace, bool) {
	store, err := workspaces.Load()
	if err != nil {
		return workspaces.Workspace{}, false
	}
	w, ok := store.Find(id)
	return w, ok && w.Link != "" && w.ID != workspaces.Local
}

func (c *Controller) submitPaired(t model.Thread, req model.SendRequest, replaceFrom int) int {
	if c.Closed || c.RemoteHost() || req.ExecutionID != "" || t.Automation != "" || agentpolicy.Unattended(req.Policy) ||
		req.From != nil && req.From.Kind != model.SourceRetry || req.EditBranch != nil {
		return c.pairedError(tr("Paired agents require an interactive conversation on the project computer"))
	}
	if own, snapshots := model.SplitReferenceContext(req.Text); len(snapshots) > 0 || len(model.ThreadMentions(own)) > 0 || model.HasAgentReferences(own, req.Parts) {
		return c.pairedError(tr("Paired agents can reference project files only. Remove agent and conversation mentions."))
	}
	cwd := req.Project
	if cwd == "" {
		cwd = c.Cwd
	}
	d := req.AgentDevice
	if t.ID != 0 {
		cwd = c.ThreadWorkspace(t.ID)
		if t.AgentDevice.ID == "" || d.ID != t.AgentDevice.ID || d.ProfileID != t.AgentDevice.ProfileID || t.ProfileID != pairedProfile(d) ||
			req.Agent != "" && req.Agent != t.Agent || req.ProfileID != "" && req.ProfileID != t.ProfileID {
			return c.pairedError(tr("Start a new conversation to change the agent computer or account"))
		}
		req.Agent, d = t.Agent, t.AgentDevice
		if !req.ExplicitSettings {
			req.Model, req.Effort = t.AgentConfig.Model, t.AgentConfig.Effort
		}
	}
	if !c.hasHostProject(cwd) || c.isInternalWorkspace(cwd) || !pairedAgentSupported(req.Agent) || d.ProfileID == "" {
		return c.pairedError(tr("Choose a local project and an available paired agent"))
	}
	w, ok := pairedWorkspace(d.ID)
	if !ok {
		return c.pairedError(tr("The agent computer is no longer paired. Check your workspaces."))
	}
	d.Name = w.Name
	req.AgentDevice, req.ProfileID, req.Project, req.Policy = d, pairedProfile(d), cwd, "on-request"
	project, err := workspace.Open(cwd)
	if err != nil {
		return c.pairedError(tr("Choose a local project folder below the home or filesystem root"))
	}
	// Transfer ownership to the worker only after the turn has been saved.
	started := false
	defer func() {
		if !started {
			project.Close()
		}
	}()
	var files []string
	for _, path := range req.Attachments {
		rel, err := filepath.Rel(cwd, path)
		if err != nil || !project.CanReadText(rel) {
			return c.pairedError(tr("Paired agents can only read text files inside the selected project"))
		}
		files = append(files, filepath.ToSlash(rel))
	}
	if t.Busy || t.Loading {
		return c.enqueue(t.ID, req)
	}
	if t.ID != 0 && !t.HistoryLoaded {
		if !c.openPaired(t) {
			return c.pairedError(tr("Could not load the local history for this paired conversation"))
		}
		t = c.ThreadWithID(t.ID)
	}
	if replaceFrom >= 0 {
		t.Messages = t.Messages[:replaceFrom:replaceFrom]
	}
	input := req.Text
	if len(files) > 0 {
		listed, _ := json.Marshal(files)
		input += "\n\nAttached project files (read using workspace_read): " + string(listed)
	}
	if req.TurnNote != "" {
		input = req.TurnNote + "\n\n" + input
	}
	if note := buildHandoffContextNote(t.Messages, handoffContextBudgetChars); note != "" {
		input = note + "\n\n" + input
	}
	if len(input) > 2<<20 {
		return c.pairedError(tr("The message is too long to send to a paired computer"))
	}
	if t.ID == 0 {
		t = model.Thread{ID: c.NextID(), ServerID: "paired-" + textutil.NewID(), AgentDevice: d, Agent: req.Agent, ProfileID: req.ProfileID,
			Title: msgfmt.ConversationTitle("", req.Text, ""), Project: filepath.Base(cwd), MemoryDisabled: true, PermissionPolicy: "on-request"}
	}
	ctx, cancel := context.WithCancel(c.parentContext())
	run := &pairedRun{c: c, id: t.ID, turnID: textutil.NewID(), cwd: cwd, deviceID: d.ID, project: project, ctx: ctx, cancel: cancel}
	project.Review, project.Command = run.review, runRemoteWork
	now := time.Now().UnixMilli()
	next := t
	next.Loaded, next.HistoryLoaded, next.Busy, next.StopRequested = true, true, true, false
	next.TurnID, next.Status, next.LastActivityAt, next.StartedAtMs, next.CompletedAtMs = run.turnID, "", now, now, 0
	next.LastOutputAtMs = 0
	next.AgentConfig = model.AgentConfig{Set: true, Model: req.Model, Effort: req.Effort}
	next.LaunchModel, next.LaunchEffort = req.Model, req.Effort
	msgfmt.ResetTurnOutput(&next)
	next.Messages = append(t.Messages[:len(t.Messages):len(t.Messages)], model.Message{ID: c.NextID(), Role: "user", Content: req.Text,
		Attachments: req.Attachments, Parts: req.Parts, From: req.From, SentAtMs: now, TurnID: run.turnID, MemoryControl: true})
	if err := history.SavePaired(next); err != nil {
		cancel()
		return c.pairedError(tr("Could not save the local conversation history"))
	}
	if c.paired.runs == nil {
		c.paired.runs = map[int]*pairedRun{}
	}
	c.paired.runs[t.ID] = run
	if req.ThreadID == 0 {
		c.AddThread(cwd, t)
	}
	c.Update(t.ID, func(t *model.Thread) { *t = next })
	turn := svcproto.AgentTurn{Agent: t.Agent, ProfileID: d.ProfileID, Model: req.Model, Effort: req.Effort, Input: input}
	connect := c.paired.connect
	if connect == nil {
		connect = workspaces.ConnectAgent
	}
	started = true
	c.goBg(func() {
		defer project.Close()
		defer cancel()
		cl, err := connect(ctx, w.Link)
		if err != nil {
			err = errors.New(workspaces.AgentConnectionMessage(err))
		} else {
			err = cl.RunAgent(ctx, turn, run)
		}
		c.Dispatch(func() { run.finish(err) })
	})
	return t.ID
}

func (r *pairedRun) current() bool {
	return r.c.paired.runs[r.id] == r && r.c.ThreadWorkspace(r.id) == r.cwd
}

func (r *pairedRun) checkpoint(t model.Thread) bool {
	if history.SavePaired(t) != nil {
		r.historyFailed = true
		r.cancel()
		return false
	}
	return true
}

func (r *pairedRun) active(ctx context.Context) bool {
	if ctx.Err() != nil || !r.current() || !r.c.hasHostProject(r.cwd) {
		return false
	}
	t := r.c.ThreadWithID(r.id)
	if !t.Busy || t.StopRequested || t.TurnID != r.turnID || t.AgentDevice.ID != r.deviceID {
		return false
	}
	_, ok := pairedWorkspace(r.deviceID)
	return ok
}

func (r *pairedRun) review(ctx context.Context, tool, detail string) bool {
	type card struct {
		allowed bool
		id      json.RawMessage
		answer  chan bool
	}
	c := r.c
	scope := interaction.ScopeKey("paired", r.id, r.deviceID, filepath.Clean(r.cwd), tool)
	request, ok := async.OnMain(ctx, c.Dispatch, func() card {
		if !r.active(ctx) {
			return card{}
		}
		if c.RememberedApprovalScope(scope) {
			return card{allowed: true}
		}
		t := c.ThreadWithID(r.id)
		action := tr("Allow this paired agent to write to the project?")
		if tool == workspace.Run {
			action = tr("Run this command on the project computer? It can access files outside the project.")
		}
		id, ch := c.AskUserScoped(t, action, t.AgentDevice.Name+" · "+r.cwd+"\n"+detail, scope)
		r.approval = id
		return card{id: id, answer: ch}
	})
	if !ok {
		return false
	}
	if !request.allowed && (request.answer == nil || !c.waitUserContext(ctx, request.id, request.answer)) {
		return false
	}
	active, ok := async.OnMain(ctx, c.Dispatch, func() bool {
		if !r.active(ctx) {
			return false
		}
		// Durably mark an approved operation before starting it. On a
		// service restart, retry must verify progress instead of replaying
		// the original prompt as though nothing had happened.
		return r.checkpoint(c.ThreadWithID(r.id))
	})
	return ok && active
}

func (r *pairedRun) Text(delta string) error {
	if delta == "" || r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	// Coalesce a burst into one controller update per executor pass.
	r.textMu.Lock()
	empty := r.text.Len() == 0
	r.text.WriteString(delta)
	r.textMu.Unlock()
	if !empty {
		return nil
	}
	c := r.c
	c.Dispatch(func() {
		r.textMu.Lock()
		chunk := r.text.String()
		r.text.Reset()
		r.textMu.Unlock()
		if !r.current() {
			return
		}
		c.Update(r.id, func(t *model.Thread) {
			if t.StopRequested {
				return
			}
			now := time.Now().UnixMilli()
			n := len(t.Messages)
			if n == 0 || t.Messages[n-1].Role != "assistant" {
				t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: "assistant", TurnID: r.turnID, StartedAtMs: now})
			}
			t.Messages[len(t.Messages)-1].Content += chunk
			t.LastOutputAtMs = now
		})
	})
	return nil
}

func (r *pairedRun) Tool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	c := r.c
	id, ok := async.OnMain(ctx, c.Dispatch, func() int {
		if !r.active(ctx) {
			return 0
		}
		// Store only the operation name and the project-relative path. Tool
		// content, command arguments and output never go into the transcript.
		var file struct {
			Path string `json:"path,omitempty"`
		}
		_ = json.Unmarshal(args, &file)
		brief, _ := json.Marshal(file)
		id := c.NextID()
		c.Update(r.id, func(t *model.Thread) {
			now := time.Now().UnixMilli()
			t.Messages = append(t.Messages, model.Message{ID: id, Role: "tool", Kind: "mcpToolCall", Status: "inProgress",
				TurnID: r.turnID, ItemID: fmt.Sprint(id), StartedAtMs: now, Item: &model.Activity{Server: "workspace", Tool: name, Arguments: brief}})
			t.LastOutputAtMs = now
		})
		return id
	})
	if !ok || id == 0 {
		r.cancel()
		return "", context.Canceled
	}
	text, err := r.project.Call(ctx, svcproto.WorkspaceCall{Tool: name, Arguments: args})
	c.Dispatch(func() {
		if !r.current() {
			return
		}
		c.Update(r.id, func(t *model.Thread) {
			for i := len(t.Messages) - 1; i >= 0; i-- {
				if m := &t.Messages[i]; m.ID == id {
					m.CompletedAtMs = time.Now().UnixMilli()
					m.Status = "completed"
					if err != nil {
						m.Status = "failed"
					}
					break
				}
			}
			if workspace.NeedsApproval(name) && err == nil {
				r.checkpoint(*t)
			}
		})
	})
	return text, err
}

func (r *pairedRun) finish(err error) {
	c := r.c
	if id := r.approval; c.miyaPending[string(id)] != nil {
		delete(c.miyaPending, string(id))
		c.removeRequest(id)
	}
	if c.paired.runs[r.id] != r {
		return
	}
	delete(c.paired.runs, r.id)
	if r.historyFailed {
		err = errors.New(tr("Could not save the local conversation history"))
	}
	c.Update(r.id, func(t *model.Thread) {
		if t.TurnID != r.turnID {
			return
		}
		now := time.Now().UnixMilli()
		t.Busy, t.TurnID, t.CompletedAtMs, t.LastActivityAt = false, "", now, now
		for i := len(t.Messages) - 1; i >= 0 && t.Messages[i].TurnID == r.turnID; i-- {
			m := &t.Messages[i]
			if m.Role == "assistant" {
				m.CompletedAtMs = now
			}
		}
		if t.StopRequested {
			t.Status = model.StatusStopped
			t.QueueHeld = true
		} else if err != nil {
			t.Status = strings.TrimSpace(err.Error())
			t.QueueHeld = true
			t.Messages = append(t.Messages, model.Message{ID: c.NextID(), Role: "error", Status: "failed", TurnID: r.turnID, Content: t.Status, CompletedAtMs: now})
		}
		if err := history.SavePaired(*t); err != nil {
			t.Status = tr("Could not save the local conversation history")
			t.QueueHeld = true
		}
	})
}
