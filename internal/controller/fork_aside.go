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
	claude "miya/internal/agent/claude/native"
	"miya/internal/agent/claude/native/transcript"
	codex "miya/internal/agent/codex/native"
	agentpolicy "miya/internal/agent/policy"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
)

const asideContextMaxRunes = 8000

// ForkThread creates a new independent conversation branched from threadID.
// When messageID > 0, the branch keeps history up through the turn that
// messageID belongs to; when messageID == 0, it branches from the end of the
// conversation. The original conversation and its session remain untouched.
func (c *Controller) ForkThread(threadID, messageID int) (int, error) {
	if c.Remote != nil {
		var id int
		if err := c.Remote.Call("fork", svcproto.ForkRequest{Thread: threadID, Message: messageID}, &id); err != nil {
			return 0, err
		}
		return id, nil
	}
	src := c.ThreadWithID(threadID)
	if src.ID == 0 {
		return 0, errors.New(tr("Conversation not found."))
	}
	if src.Loading {
		return 0, errors.New(tr("Wait for the conversation to finish loading before forking."))
	}
	cwd := c.ThreadWorkspace(src.ID)
	if cwd == "" {
		cwd = c.Cwd
	}
	agentID := model.ThreadAgent(src)

	kept, promptCount, nextTurnID := sliceForkMessages(src.Messages, messageID)
	fork := c.newBranch(src, kept, cwd)

	// For Claude Code, fork the native JSONL transcript synchronously (fast local
	// file copy) so the branched thread resumes natively with full history.
	if agentID == agentmeta.Claude && src.ServerID != "" {
		configDir := c.claudeConfigDirForProfile(model.ThreadProfileID(src))
		if path := transcript.FindIn(configDir, cwd, src.ServerID); path != "" {
			if forkedID, err := transcript.ForkThrough(path, promptCount); err == nil && forkedID != "" {
				fork.ServerID = forkedID
				fork.Resumed = true
			}
		}
		if fork.ServerID == "" {
			fork.ServerID = claude.NewSessionID()
		}
	}

	c.AddThread(cwd, fork)
	c.SelectThread(fork)

	// Copy Git checkpoint refs for the kept turns so the fork has independent
	// restore history.
	if c.checkpoints.mgr != nil {
		srcKey := checkpointConvKey(src)
		dstKey := checkpointConvKey(fork)
		if srcKey != "" && dstKey != "" {
			parentCtx := c.parentContext()
			go func() {
				ctx, cancel := context.WithTimeout(parentCtx, checkpointEndTimeout)
				defer cancel()
				_ = c.checkpoints.mgr.ForkConversation(ctx, cwd, srcKey, dstKey, messageID)
			}()
		}
	}

	// For Codex, ask app-server to fork the native thread in the background if
	// available; if unsupported, the conversation still works via normal send.
	if agentID == agentmeta.Codex && src.ServerID != "" {
		pid := model.ThreadProfileID(src)
		if client := c.codexClientForProfile(pid); client != nil {
			forkID := fork.ID
			srcServerID := src.ServerID
			parentCtx := c.parentContext()
			go func() {
				ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
				defer cancel()
				var res codex.ThreadResponse
				if err := client.Call(ctx, "thread/fork", map[string]any{"threadId": srcServerID}, &res); err != nil || res.Thread.ID == "" {
					return
				}
				newServerID := res.Thread.ID
				if nextTurnID != "" {
					_ = client.Call(ctx, "thread/revert", map[string]any{"threadId": newServerID, "beforeTurnId": nextTurnID}, nil)
				}
				c.Dispatch(func() {
					if c.codexClientForProfile(pid) != client {
						return
					}
					c.Update(forkID, func(th *model.Thread) {
						if th.ServerID == "" {
							th.ServerID = newServerID
							th.Resumed = true
							if len(res.Sandbox) > 0 {
								th.NativeSandbox = res.Sandbox
							}
						}
					})
				})
			}()
		}
	}

	return fork.ID, nil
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
	edit := &model.EditBranch{
		SessionID:   src.ServerID,
		Message:     m,
		HistoryNote: buildHandoffContextNote(branch.Messages, handoffContextBudgetChars),
	}
	// A mixed-profile transcript does not map to one native session. Keep
	// the source identity even when there is no usable native fork point.
	if src.ServerID != "" && len(src.ProfileSessions) == 0 {
		edit.PromptIndex = countCompletedUserTurns(branch)
		edit.PromptCount = countCompletedUserTurns(src)
	}
	req := model.SendRequest{
		ThreadID:      branch.ID,
		Text:          text,
		Attachments:   msgfmt.MessageAttachments(m),
		MemoryControl: m.MemoryControl,
		Model:         src.LaunchModel,
		Effort:        src.LaunchEffort,
		EditBranch:    edit,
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

// sliceForkMessages returns the prefix of messages to keep when forking at
// messageID (0 keeps all messages), the number of user turns kept, and the
// TurnID of the next cut turn (for Codex thread/revert) if any.
func sliceForkMessages(messages []model.Message, messageID int) (kept []model.Message, promptCount int, nextTurnID string) {
	if len(messages) == 0 {
		return nil, 0, ""
	}
	if messageID == 0 {
		for _, m := range messages {
			if m.Role == "user" {
				promptCount++
			}
		}
		return append([]model.Message(nil), messages...), promptCount, ""
	}
	targetIdx := -1
	for i, m := range messages {
		if m.ID == messageID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return sliceForkMessages(messages, 0)
	}
	// Include everything in the target message's turn up to the next user prompt.
	cut := len(messages)
	for i := targetIdx + 1; i < len(messages); i++ {
		if messages[i].Role == "user" {
			cut = i
			nextTurnID = messages[i].TurnID
			break
		}
	}
	for i := 0; i < cut; i++ {
		if messages[i].Role == "user" {
			promptCount++
		}
	}
	return append([]model.Message(nil), messages[:cut]...), promptCount, nextTurnID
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
