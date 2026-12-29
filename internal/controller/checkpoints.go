package controller

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/checkpoints"
	"miya/internal/memory/manager"
	svcproto "miya/internal/service/protocol"
)

const (
	checkpointBeginTimeout = 5 * time.Second
	checkpointEndTimeout   = 30 * time.Second
	checkpointMaxTurnPatch = 256 << 10
	checkpointPeerWindow   = 3 * 24 * time.Hour
	checkpointSweepFirst   = 10 * time.Minute
	checkpointSweepEvery   = 24 * time.Hour
)

type checkpointControllerState struct {
	mgr       *checkpoints.Manager
	turnSeq   atomic.Uint64
	sweepStop func()
}

func (c *Controller) checkpointsManager() *checkpoints.Manager {
	if c.checkpoints.mgr == nil {
		c.checkpoints.mgr = checkpoints.NewManager()
	}
	return c.checkpoints.mgr
}

func checkpointConvKey(t model.Thread) string {
	if t.ServerID != "" {
		return t.ServerID
	}
	if t.ID != 0 {
		return fmt.Sprintf("thread-%d", t.ID)
	}
	return ""
}

func (c *Controller) checkpointBeforeSend(t model.Thread, req *model.SendRequest, cwd string) (tempKey string) {
	if c.Remote != nil || cwd == "" || req == nil || c.isInternalWorkspace(cwd) {
		return ""
	}
	// Skip pure slash commands like /compact or /fast; they don't start an edit turn.
	if manager.Command(req.Text) {
		return ""
	}
	mgr := c.checkpointsManager()
	convKey := checkpointConvKey(t)
	if convKey == "" {
		seq := c.checkpoints.turnSeq.Add(1)
		convKey = fmt.Sprintf("pending-%d", seq)
		tempKey = convKey
	}
	turnID := fmt.Sprintf("t-%d-%d", time.Now().UnixMilli(), c.checkpoints.turnSeq.Add(1))
	peers := c.collectCheckpointPeers(t.ID, convKey)

	ctx, cancel := context.WithTimeout(c.parentContext(), checkpointBeginTimeout)
	defer cancel()
	_, note, err := mgr.BeginTurn(ctx, cwd, convKey, turnID, 0, peers)
	if err != nil {
		return tempKey
	}
	if note != "" {
		if req.TurnNote == "" {
			req.TurnNote = note
		} else {
			req.TurnNote += "\n\n" + note
		}
	}
	c.ensureCheckpointSweep()
	return tempKey
}

func (c *Controller) checkpointAfterSend(tempKey string, threadID int) {
	if threadID == 0 || c.checkpoints.mgr == nil {
		return
	}
	t := c.ThreadWithID(threadID)
	newKey := checkpointConvKey(t)
	if newKey == "" {
		newKey = fmt.Sprintf("thread-%d", threadID)
	}
	if tempKey != "" {
		c.checkpoints.mgr.RebindConversation(tempKey, newKey)
	}
	// Link the latest user message on t to the active checkpoint turn.
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Role == "user" && t.Messages[i].ID != 0 {
			c.checkpoints.mgr.SetActiveMessageID(newKey, t.Messages[i].ID)
			break
		}
	}
}

func (c *Controller) checkpointOnThreadUpdate(old, next model.Thread, cwd string) {
	if c.Remote != nil || c.checkpoints.mgr == nil || next.ID == 0 {
		return
	}
	mgr := c.checkpoints.mgr
	if old.ServerID == "" && next.ServerID != "" {
		mgr.RebindConversation(fmt.Sprintf("thread-%d", next.ID), next.ServerID)
	}
	convKey := checkpointConvKey(next)
	if convKey != "" && len(next.Messages) > len(old.Messages) {
		for i := len(next.Messages) - 1; i >= len(old.Messages); i-- {
			if next.Messages[i].Role == "user" && next.Messages[i].ID != 0 {
				mgr.SetActiveMessageID(convKey, next.Messages[i].ID)
				break
			}
		}
	}
	if old.Busy && !next.Busy {
		if convKey == "" {
			return
		}
		if _, _, ok := mgr.ActiveTurn(convKey); !ok {
			return
		}
		threadID := next.ID
		parentCtx := c.parentContext()
		go func() {
			ctx, cancel := context.WithTimeout(parentCtx, checkpointEndTimeout)
			defer cancel()
			rec, err := mgr.EndTurn(ctx, cwd, convKey, "")
			if err != nil || rec.TotalFiles == 0 || rec.After == "" {
				return
			}
			diffRes, err := mgr.TurnDiff(ctx, cwd, convKey, rec.TurnID, "")
			if err != nil || strings.TrimSpace(diffRes.Patch) == "" {
				return
			}
			patch := diffRes.Patch
			stats := model.CountDiffLines(patch)
			if len(patch) > checkpointMaxTurnPatch {
				patch = patch[:checkpointMaxTurnPatch]
			}
			c.Dispatch(func() {
				if c.Closed {
					return
				}
				cur := c.ThreadWithID(threadID)
				if cur.ID == 0 || cur.Busy || turnAlreadyHasDiff(cur.Messages) {
					return
				}
				c.Update(threadID, func(t *model.Thread) {
					if turnAlreadyHasDiff(t.Messages) {
						return
					}
					statsCopy := stats
					t.Messages = append(t.Messages, model.Message{
						ID:            c.NextID(),
						Role:          "activity",
						Kind:          "diff",
						ItemID:        "checkpoint:" + rec.TurnID,
						TurnID:        latestTurnMessageTurnID(t.Messages, rec.TurnID),
						Content:       patch,
						DiffStats:     &statsCopy,
						Status:        "completed",
						CompletedAtMs: rec.CompletedAt.UnixMilli(),
					})
				})
			})
		}()
	}
}

func latestTurnMessageTurnID(messages []model.Message, fallback string) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if id := strings.TrimSpace(messages[i].TurnID); id != "" {
			return id
		}
		if messages[i].Role == "user" {
			break
		}
	}
	return fallback
}

func turnAlreadyHasDiff(messages []model.Message) bool {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			break
		}
		if strings.EqualFold(messages[i].Kind, "diff") && strings.TrimSpace(messages[i].Content) != "" {
			return true
		}
	}
	return false
}

func (c *Controller) checkpointRemoveThread(id int, serverID, cwd string) {
	if c.Remote != nil || c.checkpoints.mgr == nil {
		return
	}
	mgr := c.checkpoints.mgr
	keys := []string{}
	if serverID != "" {
		keys = append(keys, serverID)
	}
	if id != 0 {
		keys = append(keys, fmt.Sprintf("thread-%d", id))
	}
	if len(keys) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), checkpointEndTimeout)
		defer cancel()
		for _, k := range keys {
			_ = mgr.DeleteConversation(ctx, cwd, k)
		}
	}()
}

// ThreadCheckpoints returns the recorded per-turn Git snapshots for threadID.
func (c *Controller) ThreadCheckpoints(threadID int) []checkpoints.TurnRecord {
	if c.checkpoints.mgr == nil {
		return nil
	}
	t := c.ThreadWithID(threadID)
	key := checkpointConvKey(t)
	if key == "" {
		return nil
	}
	return c.checkpoints.mgr.Turns(key)
}

// TurnCheckpointDiff returns the files changed and unified patch for one turn.
func (c *Controller) TurnCheckpointDiff(ctx context.Context, threadID int, turnID, path string) (checkpoints.DiffResult, error) {
	t := c.ThreadWithID(threadID)
	if t.ID == 0 {
		return checkpoints.DiffResult{}, checkpoints.ErrNotFound
	}
	return c.checkpointsManager().TurnDiff(ctx, c.ThreadWorkspace(threadID), checkpointConvKey(t), turnID, path)
}

// ConversationCheckpointDiff returns the net diff across all recorded turns of threadID.
func (c *Controller) ConversationCheckpointDiff(ctx context.Context, threadID int, path string) (checkpoints.DiffResult, error) {
	t := c.ThreadWithID(threadID)
	if t.ID == 0 {
		return checkpoints.DiffResult{}, checkpoints.ErrNotFound
	}
	return c.checkpointsManager().ConversationDiff(ctx, c.ThreadWorkspace(threadID), checkpointConvKey(t), path)
}

// PreviewRestoreCheckpoint lists the files that restoring to before turnID
// would modify, without touching the working tree.
func (c *Controller) PreviewRestoreCheckpoint(ctx context.Context, threadID int, turnID, previewPath string) (checkpoints.RestorePreview, error) {
	t := c.ThreadWithID(threadID)
	if t.ID == 0 {
		return checkpoints.RestorePreview{}, checkpoints.ErrNotFound
	}
	cwd := c.ThreadWorkspace(threadID)
	mgr := c.checkpointsManager()
	busy := repoHasBusyPeer(ctx, mgr, cwd, c.busyPeerPaths(threadID))
	return mgr.RestorePreview(ctx, cwd, checkpointConvKey(t), turnID, previewPath, busy)
}

// RestorePreviewFetch reads the thread and its peers on the controller's
// thread. Only the returned Git or RPC work may run in the background.
func (c *Controller) RestorePreviewFetch(threadID, messageID int) func() svcproto.RestorePreview {
	if remote := c.Remote; remote != nil {
		return func() svcproto.RestorePreview {
			var out svcproto.RestorePreview
			_ = remote.Call("checkpointPreview", svcproto.RestorePreviewRequest{Thread: threadID, Message: messageID}, &out)
			return out
		}
	}
	mgr := c.checkpoints.mgr
	if mgr == nil {
		return nil
	}
	key := checkpointConvKey(c.ThreadWithID(threadID))
	turnID, ok := mgr.TurnIDForMessage(key, messageID)
	if !ok {
		return nil
	}
	parent, cwd := c.parentContext(), c.ThreadWorkspace(threadID)
	peers := c.busyPeerPaths(threadID)
	return func() svcproto.RestorePreview {
		ctx, cancel := context.WithTimeout(parent, checkpointBeginTimeout)
		defer cancel()
		busy := repoHasBusyPeer(ctx, mgr, cwd, peers)
		preview, err := mgr.RestorePreview(ctx, cwd, key, turnID, "", busy)
		if err != nil {
			return svcproto.RestorePreview{}
		}
		files := make([]string, 0, len(preview.Files))
		for _, f := range preview.Files {
			files = append(files, f.Path)
		}
		return svcproto.RestorePreview{
			Available:     len(files) > 0,
			Files:         files,
			BlockedReason: preview.BlockedReason,
		}
	}
}

// restoreFilesForMessage restores files to before messageID when a checkpoint exists.
func (c *Controller) restoreFilesForMessage(threadID, messageID int) error {
	t := c.ThreadWithID(threadID)
	key := checkpointConvKey(t)
	if t.ID == 0 || key == "" || c.checkpoints.mgr == nil {
		return nil
	}
	turnID, ok := c.checkpoints.mgr.TurnIDForMessage(key, messageID)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(c.parentContext(), checkpointEndTimeout)
	defer cancel()
	_, err := c.RestoreCheckpoint(ctx, threadID, turnID, nil)
	return err
}

// RestoreCheckpoint safely restores only the files threadID modified from
// turnID onward, refusing when another conversation in the same repo is active
// and capturing a safety snapshot first.
func (c *Controller) RestoreCheckpoint(ctx context.Context, threadID int, turnID string, allowedPaths []string) (checkpoints.RestoreResult, error) {
	t := c.ThreadWithID(threadID)
	if t.ID == 0 {
		return checkpoints.RestoreResult{}, checkpoints.ErrNotFound
	}
	cwd := c.ThreadWorkspace(threadID)
	mgr := c.checkpointsManager()
	busy := repoHasBusyPeer(ctx, mgr, cwd, c.busyPeerPaths(threadID))
	return mgr.Restore(ctx, cwd, checkpointConvKey(t), turnID, allowedPaths, busy)
}

func (c *Controller) collectCheckpointPeers(selfThreadID int, selfConvKey string) []checkpoints.ConcurrentPeer {
	mgr := c.checkpointsManager()
	cutoff := time.Now().Add(-checkpointPeerWindow).UnixMilli()
	seen := map[int]struct{}{}
	var peers []checkpoints.ConcurrentPeer

	addThread := func(cwd string, other model.Thread) {
		if other.ID == 0 || other.ID == selfThreadID {
			return
		}
		if _, dup := seen[other.ID]; dup {
			return
		}
		seen[other.ID] = struct{}{}
		otherKey := checkpointConvKey(other)
		if otherKey == "" || otherKey == selfConvKey {
			return
		}
		running := other.Busy || other.TaskPending || c.hasPendingApproval(other.ServerID)
		if !running && other.LastActivityAt > 0 && other.LastActivityAt < cutoff {
			return
		}
		peer := checkpoints.ConcurrentPeer{
			ConvKey: otherKey,
			Title:   other.Title,
			Agent:   model.ThreadAgent(other),
			Cwd:     cwd,
			Running: running,
		}
		if running {
			if _, before, ok := mgr.ActiveTurn(otherKey); ok {
				peer.RunningBefore = before
			}
		} else {
			peer.RecentFiles = mgr.RecentChangedFiles(otherKey, 3)
			if len(peer.RecentFiles) == 0 {
				return
			}
		}
		peers = append(peers, peer)
	}

	if c.Threads != nil {
		for _, other := range c.Threads() {
			addThread(c.Cwd, other)
		}
	}
	for path, list := range c.ProjectCache {
		for _, other := range list {
			addThread(path, other)
		}
	}
	return peers
}

func (c *Controller) busyPeerPaths(excludeThreadID int) []string {
	var paths []string
	collect := func(path string, list []model.Thread) {
		for _, other := range list {
			if other.ID == 0 || other.ID == excludeThreadID {
				continue
			}
			if other.Busy || other.TaskPending || c.hasPendingApproval(other.ServerID) {
				paths = append(paths, path)
				return
			}
		}
	}
	if c.Threads != nil {
		collect(c.Cwd, c.Threads())
	}
	for path, list := range c.ProjectCache {
		if path != c.Cwd {
			collect(path, list)
		}
	}
	return paths
}

func repoHasBusyPeer(ctx context.Context, mgr *checkpoints.Manager, cwd string, paths []string) bool {
	top, ok := mgr.RepoTop(ctx, cwd)
	if !ok {
		return false
	}
	for _, path := range paths {
		if otherTop, ok := mgr.RepoTop(ctx, path); ok && otherTop == top {
			return true
		}
	}
	return false
}

func (c *Controller) ensureCheckpointSweep() {
	if c.checkpoints.sweepStop != nil || c.Remote != nil {
		return
	}
	ctx, cancel := context.WithCancel(c.parentContext())
	c.checkpoints.sweepStop = cancel
	go func() {
		timer := time.NewTimer(checkpointSweepFirst)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		c.sweepCheckpointsOnce(ctx)
		ticker := time.NewTicker(checkpointSweepEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c.sweepCheckpointsOnce(ctx)
			}
		}
	}()
}

func (c *Controller) sweepCheckpointsOnce(ctx context.Context) {
	type sweepSnap struct {
		mgr  *checkpoints.Manager
		dirs []string
	}
	snap, ok := async.OnMain(ctx, c.Dispatch, func() sweepSnap {
		if c.checkpoints.mgr == nil {
			return sweepSnap{}
		}
		dirs := make([]string, 0, len(c.ProjectCache)+1)
		if c.Cwd != "" {
			dirs = append(dirs, c.Cwd)
		}
		for path := range c.ProjectCache {
			dirs = append(dirs, path)
		}
		return sweepSnap{mgr: c.checkpoints.mgr, dirs: dirs}
	})
	if !ok || snap.mgr == nil {
		return
	}
	seen := map[string]struct{}{}
	for _, dir := range snap.dirs {
		top, ok := snap.mgr.RepoTop(ctx, dir)
		if !ok {
			continue
		}
		if _, dup := seen[top]; dup {
			continue
		}
		seen[top] = struct{}{}
		_, _ = checkpoints.SweepExpired(ctx, top, checkpoints.DefaultRetention, time.Now())
	}
}

func (c *Controller) stopCheckpoints() {
	if c.checkpoints.sweepStop != nil {
		c.checkpoints.sweepStop()
		c.checkpoints.sweepStop = nil
	}
}
