package controller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/agent/claude/native/transcript"
	codexagent "miya/internal/agent/codex"
	codex "miya/internal/agent/codex/native"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
)

const asideContextMaxRunes = 8000

// ForkThread opens an independent branch in the requesting window. A message
// fork stops before the selected prompt and puts it in the composer. /fork
// (messageID == 0) keeps the whole conversation and starts with a blank draft.
func (c *Controller) ForkThread(threadID, messageID int) (int, error) {
	var draft svcproto.Draft
	var err error
	if c.Remote == nil {
		draft, err = c.createFork(threadID, messageID)
	} else {
		req := svcproto.ForkRequest{Thread: threadID, Message: messageID}
		if messageID == 0 {
			err = c.Remote.Call("fork", req, &draft.Thread)
		} else {
			// Older services fork through the selected turn. Never ask one
			// to create a draft with that incompatible history.
			err = c.Remote.Call("forkDraft", req, &draft)
		}
	}
	if err != nil {
		return 0, err
	}
	if draft.Thread == 0 || draft.Thread == threadID {
		return 0, errors.New(tr("Invalid session identity"))
	}
	// The RPC response can arrive before the new thread's state snapshot.
	if c.Mirror != nil && c.Mirror.Drafts != nil && messageID != 0 {
		c.Mirror.Drafts[draft.Thread] = draft.Text
	}
	c.SelectThread(model.Thread{ID: draft.Thread, Draft: draft.Text})
	c.SetAttachments(c.windowAttachments(draft.Attachments))
	return draft.Thread, nil
}

func (c *Controller) createFork(threadID, messageID int) (svcproto.Draft, error) {
	src := c.ThreadWithID(threadID)
	if src.AgentDevice.ID != "" {
		return svcproto.Draft{}, errors.New(tr("Native commands are unavailable for paired agents"))
	}
	if src.ID == 0 {
		return svcproto.Draft{}, errors.New(tr("Conversation not found."))
	}
	if src.Loading {
		return svcproto.Draft{}, errors.New(tr("Wait for the conversation to finish loading before forking."))
	}
	cwd := c.ThreadWorkspace(src.ID)
	kept := src.Messages
	if messageID != 0 {
		cut := slices.IndexFunc(src.Messages, func(m model.Message) bool { return m.ID == messageID })
		if cut < 0 || src.Messages[cut].Role != "user" {
			return svcproto.Draft{}, errors.New(tr("This message can no longer be edited."))
		}
		kept = src.Messages[:cut]
	}
	fork := c.newBranch(src, kept, cwd)
	draft := svcproto.Draft{Thread: fork.ID}
	if messageID != 0 {
		m := src.Messages[len(kept)]
		draft.Text = msgfmt.MessageDraft(m)
		draft.Attachments = msgfmt.MessageAttachments(m)
		fork.Draft = draft.Text
		fork.PendingBranch = branchPoint(src, fork, m)
	}

	// ForkThrough(0) means the whole transcript. A first-prompt draft
	// must instead start in a fresh session, with no native history.
	if fork.Agent == agentmeta.Claude && src.ServerID != "" {
		configDir := c.claudeConfigDirForProfile(model.ThreadProfileID(src))
		if path := transcript.FindIn(configDir, cwd, src.ServerID); path != "" {
			if messageID == 0 {
				fork.ServerID, _ = transcript.ForkThrough(path, 0)
			} else if fork.PendingBranch.PromptIndex > 0 {
				point := fork.PendingBranch
				fork.ServerID, _ = transcript.ForkBeforeMessage(path, point.PromptIndex, point.Message.ItemID)
			}
			if fork.ServerID != "" {
				fork.Resumed = true
				fork.PendingBranch = nil
			}
		}
	}

	c.AddThread(cwd, fork)
	if mgr := c.checkpoints.mgr; mgr != nil && len(kept) > 0 {
		ids := make(map[int]int)
		for i, m := range kept {
			if m.Role == "user" && m.ID != 0 {
				ids[m.ID] = fork.Messages[i].ID
			}
		}
		srcKey, dstKey := checkpointConvKey(src), checkpointConvKey(fork)
		forkID, waitingForSession := fork.ID, fork.ServerID == ""
		parentCtx := c.parentContext()
		go func() {
			ctx, cancel := context.WithTimeout(parentCtx, checkpointEndTimeout)
			defer cancel()
			_ = mgr.ForkConversation(ctx, cwd, srcKey, dstKey, ids)
			if waitingForSession {
				// The first send may have rebound the temporary key before
				// the checkpoint copies were available to move.
				c.Dispatch(func() {
					if session := c.ThreadWithID(forkID).ServerID; session != "" {
						mgr.RebindConversation(dstKey, session)
					}
				})
			}
		}()
	}

	// Only /fork can use an unbounded native clone. Message forks resolve
	// their precise native boundary on the first send.
	if messageID == 0 && fork.Agent == agentmeta.Codex && src.ServerID != "" {
		pid := model.ThreadProfileID(src)
		if client := c.codexClientForProfile(pid); client != nil {
			forkID, srcServerID := fork.ID, src.ServerID
			parentCtx := c.parentContext()
			go func() {
				ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
				defer cancel()
				var res codex.ThreadResponse
				params := map[string]any{"threadId": srcServerID, "developerInstructions": codexagent.ThreadInstructions()}
				if err := client.Call(ctx, "thread/fork", params, &res); err != nil || res.Thread.ID == "" || res.Thread.ID == srcServerID {
					return
				}
				c.Dispatch(func() {
					if c.codexClientForProfile(pid) != client {
						return
					}
					c.Update(forkID, func(th *model.Thread) {
						if th.ServerID == "" && !th.Busy {
							th.ServerID = res.Thread.ID
							th.Resumed = true
							th.NativeSandbox = res.Sandbox
							th.NativeDisabledPlugins = res.DisabledPluginIDs
						}
					})
				})
			}()
		}
	}
	return draft, nil
}

// newBranch copies only conversation settings and the selected messages.
// The new conversation owns its IDs, session, draft and queue.
func (c *Controller) newBranch(src model.Thread, kept []model.Message, cwd string) model.Thread {
	cloned := make([]model.Message, len(kept))
	for i, m := range kept {
		m.ID = c.NextID()
		cloned[i] = m
	}

	baseTitle := strings.TrimSpace(src.Title)
	if baseTitle == "" {
		baseTitle = tr("Conversation")
	}
	title := baseTitle + " · " + tr("Branch")

	return model.Thread{
		ID:               c.NextID(),
		Agent:            model.ThreadAgent(src),
		ProfileID:        src.ProfileID,
		AgentConfig:      src.AgentConfig,
		LaunchModel:      src.LaunchModel,
		LaunchEffort:     src.LaunchEffort,
		MemoryDisabled:   src.MemoryDisabled,
		PermissionPolicy: src.PermissionPolicy,
		Title:            title,
		Project:          textutil.FirstNonEmpty(src.Project, filepath.Base(cwd)),
		Age:              "now",
		Loaded:           true,
		HistoryLoaded:    true,
		LastActivityAt:   time.Now().UnixMilli(),
		Messages:         cloned,
	}
}

// CanEditInBranch is separate from CanRewind: retrying a failed turn must
// still obey the agent's rules for replacing messages in the same thread.
func (c *Controller) CanEditInBranch(t model.Thread, m model.Message) bool {
	id := model.ThreadAgent(t)
	return (id == agentmeta.Pi || id == agentmeta.Antigravity) &&
		t.ID != 0 && !t.Busy && !t.Loading && !t.ReadOnly && !t.TaskPending &&
		m.ID != 0 && m.Role == "user" && msgfmt.MessageSourceOf(m) == nil &&
		len(msgfmt.DelegationResults(m)) == 0
}

// EditInBranch cuts immediately before the selected prompt. The service
// resolves the original message and attachments, never the window's draft.
func (c *Controller) EditInBranch(threadID, messageID int, text string) (int, error) {
	if c.Remote != nil {
		var id int
		err := c.Remote.Call("editInBranch", svcproto.Rewind{Thread: threadID, Message: messageID, Text: text}, &id)
		return id, err
	}
	src := c.ThreadWithID(threadID)
	cut := slices.IndexFunc(src.Messages, func(m model.Message) bool { return m.ID == messageID })
	if cut < 0 || !c.CanEditInBranch(src, src.Messages[cut]) || strings.TrimSpace(text) == "" {
		return 0, errors.New(tr("This message can no longer be edited."))
	}
	m := src.Messages[cut]
	cwd := c.ThreadWorkspace(threadID)
	branch := c.newBranch(src, src.Messages[:cut], cwd)
	req := model.SendRequest{
		ThreadID:      branch.ID,
		Text:          text,
		Attachments:   msgfmt.MessageAttachments(m),
		MemoryControl: m.MemoryControl,
		Model:         src.LaunchModel,
		Effort:        src.LaunchEffort,
		EditBranch:    branchPoint(src, branch, m),
	}
	c.AddThread(cwd, branch)
	if id := c.Submit(req); id != 0 {
		return id, nil
	}
	c.removeThreadLocal(branch.ID, "")
	return 0, errors.New(textutil.FirstNonEmpty(c.LastSubmitError, tr("Unable to send the edit. Check that the agent is ready.")))
}

// AskAside asks a read-only side question beside threadID (like /btw) without
// adding messages to threadID or interrupting an in-progress turn.
func (c *Controller) AskAside(threadID int, question string) (int, error) {
	if c.ThreadWithID(threadID).AgentDevice.ID != "" || threadID == 0 && c.paired.draft.AgentDevice.ID != "" {
		return 0, errors.New(tr("Native commands are unavailable for paired agents"))
	}
	question = strings.TrimSpace(question)
	if question == "" {
		return 0, errors.New(tr("Enter a question after /btw."))
	}
	if c.Remote != nil {
		var id int
		if err := c.Remote.Call("aside", svcproto.AsideRequest{Thread: threadID, Question: question}, &id); err != nil {
			return 0, err
		}
		return id, nil
	}

	src := c.ThreadWithID(threadID)
	cwd := c.Cwd
	agentID := c.CurrentAgent()
	title := tr("Aside")
	var (
		nativeForkID string
		modelChoice  string
		effortChoice string
		contextNote  string
	)
	if src.ID != 0 {
		if ws := c.ThreadWorkspace(src.ID); ws != "" {
			cwd = ws
		}
		agentID = model.ThreadAgent(src)
		if strings.TrimSpace(src.Title) != "" {
			title = tr("Aside: ") + strings.TrimSpace(src.Title)
		}
		if src.AgentConfig.Set {
			modelChoice, effortChoice = src.AgentConfig.Model, src.AgentConfig.Effort
		} else {
			modelChoice, effortChoice = src.LaunchModel, src.LaunchEffort
		}
		// If Claude Code has a transcript on disk, natively fork up through the
		// last completed turn so the aside sees the full conversation context
		// without touching the running main session.
		completedPrompts := countCompletedUserTurns(src)
		if agentID == agentmeta.Claude && src.ServerID != "" && completedPrompts > 0 {
			configDir := c.claudeConfigDirForProfile(model.ThreadProfileID(src))
			if path := transcript.FindIn(configDir, cwd, src.ServerID); path != "" {
				if forkedID, err := transcript.ForkThrough(path, completedPrompts); err == nil && forkedID != "" {
					nativeForkID = forkedID
				}
			}
		}
		if nativeForkID == "" {
			contextNote = buildAsideContextNote(src)
		}
	}

	asideNote := "This is a read-only side question (aside) about the main conversation. Answer concisely and directly without modifying files or running destructive commands."
	if contextNote != "" {
		asideNote += "\n\n" + contextNote
	}

	asideThread := model.Thread{
		ID:               c.NextID(),
		Agent:            agentID,
		ProfileID:        src.ProfileID,
		AgentConfig:      src.AgentConfig,
		PermissionPolicy: agentpolicy.Read,
		Title:            title,
		Project:          filepath.Base(cwd),
		Age:              "now",
		Loaded:           true,
		HistoryLoaded:    true,
		MemoryDisabled:   true,
		LastActivityAt:   time.Now().UnixMilli(),
	}
	if nativeForkID != "" {
		asideThread.ServerID = nativeForkID
		asideThread.Resumed = true
	}
	c.AddThread(cwd, asideThread)
	c.SelectThread(asideThread)

	req := model.SendRequest{
		ThreadID:      asideThread.ID,
		Agent:         agentID,
		ProfileID:     asideThread.ProfileID,
		Project:       cwd,
		Text:          question,
		Model:         modelChoice,
		Effort:        effortChoice,
		Policy:        agentpolicy.Read,
		MemoryControl: true,
		TurnNote:      asideNote,
	}
	if modelChoice != "" || effortChoice != "" {
		req.ExplicitSettings = true
	}
	sentID := c.SubmitExpanded(req)
	if sentID == 0 {
		return asideThread.ID, errors.New(tr("Unable to send side question. Check that the agent is ready."))
	}
	return sentID, nil
}

// branchPoint captures the same boundary for an inline edit and a fork
// whose first message may be sent much later.
func branchPoint(src, branch model.Thread, m model.Message) *model.EditBranch {
	edit := &model.EditBranch{
		SessionID:   src.ServerID,
		Message:     m,
		HistoryNote: buildHandoffContextNote(branch.Messages, handoffContextBudgetChars),
	}
	// A mixed-profile transcript does not map to one native session. Keep
	// the source identity even when there is no usable native fork point.
	if src.ServerID != "" && len(src.ProfileSessions) == 0 && !src.Busy {
		edit.PromptIndex = countCompletedUserTurns(branch)
		edit.PromptCount = countCompletedUserTurns(src)
	}
	return edit
}

func countCompletedUserTurns(t model.Thread) int {
	total := 0
	for _, m := range t.Messages {
		if m.Role == "user" {
			total++
		}
	}
	if t.Busy && total > 0 {
		// Exclude the currently running turn so we only fork completed turns.
		total--
	}
	return total
}

func buildAsideContextNote(t model.Thread) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Context from main conversation %q:\n", textutil.FirstNonEmpty(strings.TrimSpace(t.Title), tr("Conversation")))
	written := 0
	// Walk backward to collect the most recent user/assistant exchanges within budget.
	var lines []string
	for i := len(t.Messages) - 1; i >= 0; i-- {
		m := t.Messages[i]
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		body := strings.TrimSpace(msgfmt.WithoutBotIntro(m.Content))
		if body == "" {
			continue
		}
		role := "User"
		if m.Role == "assistant" {
			role = "Assistant"
		}
		line := fmt.Sprintf("[%s]: %s", role, textutil.ClipRunes(body, 1500))
		if written+len([]rune(line)) > asideContextMaxRunes && len(lines) > 0 {
			break
		}
		lines = append(lines, line)
		written += len([]rune(line))
	}
	if len(lines) == 0 {
		return ""
	}
	for i := len(lines) - 1; i >= 0; i-- {
		b.WriteString(lines[i])
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

// parseAsideCommand checks if text invokes /btw or /aside and returns the question.
func parseAsideCommand(text string) (question string, ok bool) {
	trimmed := strings.TrimSpace(text)
	for _, prefix := range []string{"/btw", "/aside"} {
		if trimmed == prefix {
			return "", true
		}
		if strings.HasPrefix(trimmed, prefix+" ") || strings.HasPrefix(trimmed, prefix+"\n") || strings.HasPrefix(trimmed, prefix+"\t") {
			return strings.TrimSpace(trimmed[len(prefix):]), true
		}
	}
	return "", false
}
