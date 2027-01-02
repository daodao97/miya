package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	agentmeta "miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	codexpolicy "miya/internal/agent/codex/policy"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
	"miya/internal/prefs"
	"miya/internal/textutil"
)

func (b Adapter) Send(req model.SendRequest) int {
	c := b.host
	snap := c.Snapshot()
	if !snap.Ready {
		return 0
	}
	text, attachments := req.Text, req.Attachments
	t := c.ThreadWithID(req.ThreadID)
	if req.EditBranch != nil && t.ServerID != "" {
		return 0
	}
	if t.ServerID != "" && !t.Resumed {
		b.Resume(t, &req)
		return t.ID
	}
	if t.ID == 0 {
		// Use the first request until the agent supplies a named title.
		project := textutil.FirstNonEmpty(req.Project, c.Cwd())
		profileID := textutil.FirstNonEmpty(req.ProfileID, snap.ProfileID)
		t = model.Thread{Agent: agentmeta.Codex, ProfileID: profileID, PermissionPolicy: req.Policy, ID: c.NextID(), Title: msgfmt.ConversationTitle("", text, ""), Project: filepath.Base(project), Age: "now", Loaded: true, HistoryLoaded: true}
		c.AddThread(project, t)
	}
	id := t.ID
	client := snap.Client
	if client == nil {
		c.Update(id, func(t *model.Thread) {
			t.Busy = false
			t.Status = "Codex is reconnecting…"
		})
		c.ManagedEvent(req.ExecutionID, dg.Event{State: dg.Failed, Result: dg.Result{Error: "Codex is not connected before submission"}})
		return id
	}
	cwd := c.ThreadWorkspace(id)
	modelID, effort, policy := req.Model, req.Effort, req.Policy
	serviceTier := prefs.Load("codexServiceTier")
	sentAt := time.Now().UnixMilli()
	pendingUserID := c.NextID()
	localTurn := c.Memories().BeginTurn(t, req, pendingUserID)
	c.Update(id, func(t *model.Thread) {
		msgfmt.ResetTurnOutput(t)
		t.ExecutionID = req.ExecutionID
		if !req.KeepSessionSettings {
			t.LaunchModel, t.LaunchEffort = req.Model, req.Effort
		}
		t.Busy = true
		t.LastActivityAt = sentAt
		t.Status = "Starting…"
		t.Draft = ""
		t.StopRequested = false
		content, images := msgfmt.AttachmentDisplay(text, attachments)
		t.Messages = append(t.Messages, model.Message{ID: pendingUserID, Role: "user", Content: content, Images: images, Attachments: append([]string(nil), req.Attachments...), Parts: req.Parts, From: req.From, ClientSendID: req.ClientSendID, ItemID: "pending-user", SentAtMs: sentAt, MemoryTurnID: localTurn, MemoryControl: req.MemoryControl || req.KeepSessionSettings})
	})
	go func() {
		// thread/start waits for the configured MCP servers, so thread setup and
		// turn/start each get their own budget.
		ctx, cancel := context.WithTimeout(c.Context(), 60*time.Second)
		defer cancel()
		serverID := t.ServerID
		resolved := t.NativeSandbox
		resolvedDisabled := t.NativeDisabledPlugins
		var err error
		missingThread := false
		mayHaveStarted := false
		if serverID == "" {
			var r codex.ThreadResponse
			params := ThreadParams(cwd, policy, "")
			if modelID != "" {
				params["model"] = modelID
			}
			r, err = startThread(ctx, client, params, t.Messages, &req)
			if err == nil {
				err = codexpolicy.Verify(policy, r.Sandbox, r.ApprovalPolicy)
			}
			if err == nil {
				serverID = r.Thread.ID
				if serverID == "" {
					err = fmt.Errorf("Codex returned an empty thread ID")
				} else {
					sid, sandbox, disabledPlugins := serverID, r.Sandbox, r.DisabledPluginIDs
					resolved = sandbox
					resolvedDisabled = disabledPlugins
					serverName := strings.TrimSpace(r.Thread.Name)
					c.Dispatch(func() {
						c.Update(id, func(t *model.Thread) {
							t.ServerID = sid
							t.Resumed = true
							t.NativeSandbox = sandbox
							t.NativeDisabledPlugins = disabledPlugins
							if serverName != "" {
								t.Title = serverName
							}
						})
					})
				}
			}
		}
		var result struct {
			Turn codex.Turn `json:"turn"`
		}
		if err == nil {
			err = c.BindExecution(ctx, req.ExecutionID, c.ThreadRef(model.Thread{Agent: agentmeta.Codex, ProfileID: t.ProfileID, ServerID: serverID}).URL(), "")
		}
		if err == nil {
			mem := c.Memories().PrepareInput(t, req, cwd, c.ThreadRef(model.Thread{Agent: agentmeta.Codex, ProfileID: t.ProfileID, ServerID: serverID}).URL())
			input := []map[string]any{{"type": "text", "text": composer.CollaborationTaggedInput(mem.Text(text), req.Parts), "text_elements": []any{}}}
			own, _ := model.SplitReferenceContext(text)
			input = append(input, composer.FileMentionInputs(own, cwd)...)
			input = append(input, c.AttachmentInputs(attachments)...)
			params := map[string]any{"threadId": serverID, "cwd": cwd, "input": input, "approvalPolicy": codexpolicy.ApprovalForPolicy(policy), "approvalsReviewer": codexpolicy.ReviewerForPolicy(policy), "sandboxPolicy": codexpolicy.TurnSandbox(policy, resolved)}
			var appliedDisabled json.RawMessage
			if merged, changed := MergedDisabledPluginIDs(resolvedDisabled); changed {
				params["disabledPluginIds"] = merged
				appliedDisabled, _ = json.Marshal(merged)
			}
			if modelID != "" {
				params["model"] = modelID
			}
			if effort != "" {
				params["effort"] = effort
			}
			if serviceTier != "" {
				params["serviceTierForTurn"] = serviceTier
			}
			turnCtx, turnCancel := context.WithTimeout(c.Context(), 45*time.Second)
			defer turnCancel()
			mayHaveStarted = true
			err = client.Call(turnCtx, "turn/start", params, &result)
			if codex.IsMissingThread(err, serverID) {
				// The server explicitly rejected this turn before accepting input.
				// Restore the same thread and retry once, without another user bubble.
				missingThread = true
				mayHaveStarted = false
				var resumed codex.ThreadResponse
				err = client.Call(turnCtx, "thread/resume", ThreadParams(cwd, policy, serverID), &resumed)
				if err == nil {
					err = codexpolicy.Verify(policy, resumed.Sandbox, resumed.ApprovalPolicy)
				}
				if err == nil {
					sandbox, disabledPlugins := resumed.Sandbox, resumed.DisabledPluginIDs
					resolvedDisabled = disabledPlugins
					c.Dispatch(func() {
						c.Update(id, func(t *model.Thread) {
							t.NativeSandbox = sandbox
							t.NativeDisabledPlugins = disabledPlugins
						})
					})
					params["sandboxPolicy"] = codexpolicy.TurnSandbox(policy, sandbox)
					appliedDisabled = nil
					if merged, changed := MergedDisabledPluginIDs(resolvedDisabled); changed {
						params["disabledPluginIds"] = merged
						appliedDisabled, _ = json.Marshal(merged)
					} else {
						delete(params, "disabledPluginIds")
					}
					input[0]["text"] = composer.CollaborationTaggedInput(mem.Text(text), req.Parts)
					mayHaveStarted = true
					err = client.Call(turnCtx, "turn/start", params, &result)
				}
			}
			if err == nil && len(appliedDisabled) > 0 {
				updated := appliedDisabled
				c.Dispatch(func() { c.Update(id, func(t *model.Thread) { t.NativeDisabledPlugins = updated }) })
			}
			mem.Finish(err == nil)
		}
		c.Dispatch(func() {
			if c.Snapshot().Client != client {
				c.ManagedCodexAccepted(req.ExecutionID, "", client.RuntimeEpoch(), errors.New("Codex connection changed before submission acknowledgement"), mayHaveStarted)
				return
			}
			c.ManagedCodexAccepted(req.ExecutionID, result.Turn.ID, client.RuntimeEpoch(), err, mayHaveStarted)
			if err != nil && mayHaveStarted && !codex.Refused(err) {
				// Codex may be running this turn; a returned draft invites a second
				// copy. Its bubble stays, and turn/started takes the thread over.
				c.Update(id, func(t *model.Thread) {
					if t.TurnID == "" {
						t.Busy = false
					}
					t.Status = "Codex did not confirm this message"
					c.Upsert(t, model.Message{Role: "error", Kind: "error", Status: "failed", Content: "Codex did not confirm this message (" + err.Error() + "). It may still run, so it was not returned to the composer.", ItemID: "send-error-" + fmt.Sprint(c.NextID())})
				})
				return
			}
			if err != nil {
				c.Update(id, func(t *model.Thread) {
					t.Busy = false
					if missingThread {
						t.Resumed = false
					}
					t.Status = "Send failed: " + err.Error()
					c.Upsert(t, model.Message{Role: "error", Kind: "error", Status: "failed", Content: "Send failed: " + err.Error(), ItemID: "send-error-" + fmt.Sprint(c.NextID())})
					if req.ExecutionID == "" {
						t.Draft = text
					}
					t.Loaded = t.ServerID == ""
				})
				if req.ExecutionID == "" {
					c.ReturnDraft(id, text, attachments)
				}
				return
			}
			c.Update(id, func(t *model.Thread) {
				if t.Busy {
					t.TurnID = result.Turn.ID
					t.Status = "Working…"
				}
			})
			if t := c.ThreadWithID(id); t.StopRequested && t.Busy {
				b.Stop(t)
			}
		})
	}()
	return id
}
