package checkpoints

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	overlapFilesShown = 12
	overlapRecentTurn = 3
)

// TurnRecord stores the before/after hidden snapshots for one conversation turn.
type TurnRecord struct {
	TurnID      string        `json:"turnId"`
	MessageID   int           `json:"messageId,omitempty"`
	RepoTop     string        `json:"repoTop"`
	Before      string        `json:"before"`
	After       string        `json:"after,omitempty"`
	StartedAt   time.Time     `json:"startedAt"`
	CompletedAt time.Time     `json:"completedAt,omitempty"`
	Files       []ChangedFile `json:"files,omitempty"`
	TotalFiles  int           `json:"totalFiles,omitempty"`
}

// ConcurrentPeer describes another conversation in the same workspace that may
// be editing or have recently edited files in the repository.
type ConcurrentPeer struct {
	ConvKey       string
	Title         string
	Agent         string
	Cwd           string
	Running       bool
	RunningBefore string
	RecentFiles   []string
}

// RestorePreview lists the exact files restoring to before a turn would change.
type RestorePreview struct {
	Files         []ChangedFile `json:"files"`
	Patch         string        `json:"patch,omitempty"`
	Truncated     bool          `json:"truncated,omitempty"`
	BlockedReason string        `json:"blockedReason,omitempty"`
}

// RestoreResult reports the files put back and the safety snapshot ref saved first.
type RestoreResult struct {
	Files    []ChangedFile `json:"files"`
	SavedRef string        `json:"savedRef"`
}

// Manager coordinates per-turn snapshots, safe restores, and concurrent-edit
// overlap alerts across conversations on a host.
type Manager struct {
	mu       sync.Mutex
	repoTops map[string]string // normalized cwd -> canonical repo top ("" means non-git)
	turns    map[string][]TurnRecord
	active   map[string]string   // convKey -> active turnID
	aliases  map[string][]string // convKey -> prior keys rebound into convKey
	nowFn    func() time.Time
}

// NewManager creates an empty checkpoint manager.
func NewManager() *Manager {
	return &Manager{
		repoTops: map[string]string{},
		turns:    map[string][]TurnRecord{},
		active:   map[string]string{},
		aliases:  map[string][]string{},
	}
}

func (m *Manager) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

// RepoTop returns the canonical Git repository root for cwd, caching lookups.
func (m *Manager) RepoTop(ctx context.Context, cwd string) (string, bool) {
	key := filepath.Clean(strings.TrimSpace(cwd))
	if key == "" || key == "." {
		return "", false
	}
	m.mu.Lock()
	if top, ok := m.repoTops[key]; ok {
		m.mu.Unlock()
		return top, top != ""
	}
	m.mu.Unlock()

	top, ok := LocateRepo(ctx, key)
	m.mu.Lock()
	if ok {
		m.repoTops[key] = top
	} else {
		m.repoTops[key] = ""
	}
	m.mu.Unlock()
	return top, ok
}

// BeginTurn captures the working tree before a turn starts and builds a
// concurrent-edit overlap note when another conversation is working in the same
// repository or left uncommitted edits there.
func (m *Manager) BeginTurn(ctx context.Context, cwd, convKey, turnID string, messageID int, peers []ConcurrentPeer) (TurnRecord, string, error) {
	top, ok := m.RepoTop(ctx, cwd)
	if !ok {
		return TurnRecord{}, "", nil
	}
	before, err := Snapshot(ctx, top, RefName(convKey, turnID, "before"))
	if err != nil {
		return TurnRecord{}, "", err
	}
	rec := TurnRecord{
		TurnID:    turnID,
		MessageID: messageID,
		RepoTop:   top,
		Before:    before,
		StartedAt: m.now(),
	}
	m.mu.Lock()
	m.turns[convKey] = append(m.turns[convKey], rec)
	m.active[convKey] = turnID
	m.mu.Unlock()

	note := m.buildOverlapNote(ctx, top, before, peers)
	return rec, note, nil
}

// EndTurn captures the working tree after a turn ends and records the changed
// files for that turn.
func (m *Manager) EndTurn(ctx context.Context, cwd, convKey, turnID string) (TurnRecord, error) {
	m.mu.Lock()
	if turnID == "" {
		turnID = m.active[convKey]
	}
	list := m.turns[convKey]
	idx := -1
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].TurnID == turnID {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return TurnRecord{}, ErrNotFound
	}
	rec := list[idx]
	m.mu.Unlock()

	top, err := m.resolveRepoTop(ctx, rec.RepoTop, cwd)
	if err != nil {
		return TurnRecord{}, err
	}
	after, err := Snapshot(ctx, top, RefName(convKey, turnID, "after"))
	if err != nil {
		return TurnRecord{}, err
	}
	files, err := Changes(ctx, top, rec.Before, after)
	if err != nil {
		return TurnRecord{}, err
	}
	shown := files
	if len(shown) > MaxFiles {
		shown = shown[:MaxFiles]
	}
	completed := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	list = m.turns[convKey]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].TurnID == turnID {
			list[i].After = after
			list[i].CompletedAt = completed
			list[i].Files = shown
			list[i].TotalFiles = len(files)
			rec = list[i]
			break
		}
	}
	if m.active[convKey] == turnID {
		delete(m.active, convKey)
	}
	return rec, nil
}

// Turns returns a copy of all recorded turns for convKey.
func (m *Manager) Turns(convKey string) []TurnRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.turns[convKey]
	out := make([]TurnRecord, len(list))
	for i, rec := range list {
		rec.Files = append([]ChangedFile(nil), rec.Files...)
		out[i] = rec
	}
	return out
}

// RebindConversation moves in-memory turn records and active turn tracking
// from oldKey to newKey (for example when a brand-new conversation receives
// its permanent server session ID).
func (m *Manager) RebindConversation(oldKey, newKey string) {
	if oldKey == "" || newKey == "" || oldKey == newKey {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	moved := false
	if oldTurns := m.turns[oldKey]; len(oldTurns) > 0 {
		m.turns[newKey] = append(oldTurns, m.turns[newKey]...)
		delete(m.turns, oldKey)
		moved = true
	}
	if activeTurn, ok := m.active[oldKey]; ok {
		if _, exists := m.active[newKey]; !exists {
			m.active[newKey] = activeTurn
		}
		delete(m.active, oldKey)
		moved = true
	}
	oldAliases := m.aliases[oldKey]
	if len(oldAliases) > 0 {
		delete(m.aliases, oldKey)
		moved = true
	}
	if moved {
		if m.aliases == nil {
			m.aliases = map[string][]string{}
		}
		if !slices.Contains(m.aliases[newKey], oldKey) {
			m.aliases[newKey] = append(m.aliases[newKey], oldKey)
		}
		for _, alias := range oldAliases {
			if alias != newKey && !slices.Contains(m.aliases[newKey], alias) {
				m.aliases[newKey] = append(m.aliases[newKey], alias)
			}
		}
	}
}

// ActiveTurn returns the active turn ID and its before-snapshot SHA, if any.
func (m *Manager) ActiveTurn(convKey string) (turnID, before string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tid, found := m.active[convKey]
	if !found {
		return "", "", false
	}
	list := m.turns[convKey]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].TurnID == tid {
			return tid, list[i].Before, true
		}
	}
	return "", "", false
}

// SetActiveMessageID links the active turn's checkpoint to its triggering user
// message ID so rewind/edit UI can preview and restore files for that message.
func (m *Manager) SetActiveMessageID(convKey string, messageID int) {
	if convKey == "" || messageID == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	tid, ok := m.active[convKey]
	if !ok {
		return
	}
	list := m.turns[convKey]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].TurnID == tid {
			if list[i].MessageID == 0 {
				list[i].MessageID = messageID
			}
			return
		}
	}
}

// TurnIDForMessage finds the checkpoint turn ID associated with messageID.
func (m *Manager) TurnIDForMessage(convKey string, messageID int) (string, bool) {
	if convKey == "" || messageID == 0 {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.turns[convKey]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].MessageID == messageID {
			return list[i].TurnID, true
		}
	}
	return "", false
}

// RecentChangedFiles returns deduplicated file paths touched by convKey's last
// n completed turns.
func (m *Manager) RecentChangedFiles(convKey string, n int) []string {
	if n <= 0 {
		n = overlapRecentTurn
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.turns[convKey]
	seen := map[string]struct{}{}
	var out []string
	counted := 0
	for i := len(list) - 1; i >= 0 && counted < n; i-- {
		if list[i].After == "" {
			continue
		}
		counted++
		for _, f := range list[i].Files {
			if _, ok := seen[f.Path]; ok {
				continue
			}
			seen[f.Path] = struct{}{}
			out = append(out, f.Path)
		}
	}
	return out
}

// TurnDiff returns the file list and patch for one turn.
func (m *Manager) TurnDiff(ctx context.Context, cwd, convKey, turnID, path string) (DiffResult, error) {
	rec, ok := m.findTurn(convKey, turnID)
	if !ok || rec.After == "" {
		return DiffResult{}, ErrNotFound
	}
	top, err := m.resolveRepoTop(ctx, rec.RepoTop, cwd)
	if err != nil {
		return DiffResult{}, err
	}
	return Diff(ctx, top, rec.Before, rec.After, path)
}

// ConversationDiff returns the net diff from the first recorded turn's before
// snapshot to the last completed turn's after snapshot.
func (m *Manager) ConversationDiff(ctx context.Context, cwd, convKey, path string) (DiffResult, error) {
	turns := m.Turns(convKey)
	if len(turns) == 0 {
		return DiffResult{}, ErrNotFound
	}
	first := turns[0]
	var last *TurnRecord
	for i := len(turns) - 1; i >= 0; i-- {
		if turns[i].After != "" {
			last = &turns[i]
			break
		}
	}
	if last == nil {
		return DiffResult{}, ErrNotFound
	}
	top, err := m.resolveRepoTop(ctx, first.RepoTop, cwd)
	if err != nil {
		return DiffResult{}, err
	}
	return Diff(ctx, top, first.Before, last.After, path)
}

// RestorePreview lists the files this conversation modified from turnID onward
// that currently differ from turnID's before snapshot. Even if busyPeers is
// true, preview succeeds and populates BlockedReason.
func (m *Manager) RestorePreview(ctx context.Context, cwd, convKey, turnID, previewPath string, busyPeers bool) (RestorePreview, error) {
	target, fromTurns, top, err := m.restoreContext(ctx, cwd, convKey, turnID)
	if err != nil {
		return RestorePreview{}, err
	}
	nowCommit, err := Snapshot(ctx, top, RefName(convKey, "preview", "before"))
	if err != nil {
		return RestorePreview{}, err
	}
	files, err := m.filesToPutBack(ctx, top, target, fromTurns, nowCommit, nil)
	if err != nil {
		return RestorePreview{}, err
	}
	res := RestorePreview{Files: files}
	if busyPeers {
		res.BlockedReason = ErrRepoBusy.Error()
	}
	if previewPath != "" {
		patch, err := runGit(ctx, top, nil, "diff", "--no-color", nowCommit, target.Before, "--", ":(literal)"+previewPath)
		if err == nil {
			if len(patch) > MaxPatchBytes {
				patch = patch[:MaxPatchBytes]
				res.Truncated = true
			}
			res.Patch = patch
		}
	}
	return res, nil
}

// Restore puts back only the files this conversation modified from turnID
// onward (optionally narrowed to allowedPaths). It refuses if another
// conversation in the same repo is active (busyPeers) and captures a safety
// snapshot ref before modifying any file.
func (m *Manager) Restore(ctx context.Context, cwd, convKey, turnID string, allowedPaths []string, busyPeers bool) (RestoreResult, error) {
	if busyPeers {
		return RestoreResult{}, ErrRepoBusy
	}
	target, fromTurns, top, err := m.restoreContext(ctx, cwd, convKey, turnID)
	if err != nil {
		return RestoreResult{}, err
	}
	savedRef := RefName(convKey, fmt.Sprintf("restore-%d", m.now().UnixMilli()), "before")
	savedCommit, err := Snapshot(ctx, top, savedRef)
	if err != nil {
		return RestoreResult{}, err
	}
	var allowed map[string]struct{}
	if len(allowedPaths) > 0 {
		allowed = make(map[string]struct{}, len(allowedPaths))
		for _, p := range allowedPaths {
			allowed[p] = struct{}{}
		}
	}
	files, err := m.filesToPutBack(ctx, top, target, fromTurns, savedCommit, allowed)
	if err != nil {
		return RestoreResult{}, err
	}
	if err := PutBack(ctx, top, target.Before, files); err != nil {
		return RestoreResult{SavedRef: savedRef}, err
	}
	return RestoreResult{Files: files, SavedRef: savedRef}, nil
}

// ForkConversation copies completed checkpoints for retained user messages.
// messageIDs maps their source IDs to the new branch's IDs. Independent hidden
// refs keep the branch's restore history alive if the source is deleted.
func (m *Manager) ForkConversation(ctx context.Context, cwd, srcConvKey, dstConvKey string, messageIDs map[int]int) error {
	if srcConvKey == "" || dstConvKey == "" || srcConvKey == dstConvKey || len(messageIDs) == 0 {
		return nil
	}
	srcTurns := m.Turns(srcConvKey)
	if len(srcTurns) == 0 {
		return nil
	}
	var copied []TurnRecord
	for _, rec := range srcTurns {
		newID := messageIDs[rec.MessageID]
		if rec.After == "" || rec.MessageID == 0 || newID == 0 {
			continue
		}
		top, err := m.resolveRepoTop(ctx, rec.RepoTop, cwd)
		if err != nil {
			continue
		}
		if CommitExists(ctx, top, rec.Before, rec.After) {
			_, _ = runGit(ctx, top, nil, "update-ref", RefName(dstConvKey, rec.TurnID, "before"), rec.Before)
			_, _ = runGit(ctx, top, nil, "update-ref", RefName(dstConvKey, rec.TurnID, "after"), rec.After)
		}
		rec.MessageID = newID
		copied = append(copied, rec)
	}
	if len(copied) == 0 {
		return nil
	}
	m.mu.Lock()
	// A new turn may have started in the branch while Git copied the refs.
	m.turns[dstConvKey] = append(copied, m.turns[dstConvKey]...)
	m.mu.Unlock()
	return nil
}

// DeleteConversation forgets in-memory turn records and deletes hidden Git refs
// for convKey.
func (m *Manager) DeleteConversation(ctx context.Context, cwd, convKey string) error {
	m.mu.Lock()
	var top string
	if list := m.turns[convKey]; len(list) > 0 {
		top = list[0].RepoTop
	}
	aliases := append([]string(nil), m.aliases[convKey]...)
	delete(m.turns, convKey)
	delete(m.active, convKey)
	delete(m.aliases, convKey)
	m.mu.Unlock()
	top, err := m.resolveRepoTop(ctx, top, cwd)
	if err != nil {
		return nil
	}
	var firstErr error
	for _, key := range append([]string{convKey}, aliases...) {
		if err := ForgetConversation(ctx, top, key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (m *Manager) resolveRepoTop(ctx context.Context, top, cwd string) (string, error) {
	if top != "" {
		return top, nil
	}
	resolved, ok := m.RepoTop(ctx, cwd)
	if !ok {
		return "", ErrNotGitRepo
	}
	return resolved, nil
}

func (m *Manager) findTurn(convKey, turnID string) (TurnRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.turns[convKey] {
		if rec.TurnID == turnID {
			return rec, true
		}
	}
	return TurnRecord{}, false
}

func (m *Manager) restoreContext(ctx context.Context, cwd, convKey, turnID string) (TurnRecord, []TurnRecord, string, error) {
	turns := m.Turns(convKey)
	idx := -1
	for i, rec := range turns {
		if rec.TurnID == turnID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return TurnRecord{}, nil, "", ErrNotFound
	}
	target := turns[idx]
	top, err := m.resolveRepoTop(ctx, target.RepoTop, cwd)
	if err != nil {
		return TurnRecord{}, nil, "", err
	}
	if !CommitExists(ctx, top, target.Before) {
		return TurnRecord{}, nil, "", ErrNotFound
	}
	return target, turns[idx:], top, nil
}

func (m *Manager) filesToPutBack(ctx context.Context, top string, target TurnRecord, fromTurns []TurnRecord, nowCommit string, allowed map[string]struct{}) ([]ChangedFile, error) {
	own := map[string]struct{}{}
	for _, rec := range fromTurns {
		if rec.After != "" {
			if len(rec.Files) > 0 {
				for _, f := range rec.Files {
					own[f.Path] = struct{}{}
				}
				continue
			}
			changed, err := Changes(ctx, top, rec.Before, rec.After)
			if err == nil {
				for _, f := range changed {
					own[f.Path] = struct{}{}
				}
			}
			continue
		}
		changed, err := Changes(ctx, top, rec.Before, nowCommit)
		if err == nil {
			for _, f := range changed {
				own[f.Path] = struct{}{}
			}
		}
	}
	diffNow, err := Changes(ctx, top, target.Before, nowCommit)
	if err != nil {
		return nil, err
	}
	var out []ChangedFile
	for _, f := range diffNow {
		if _, ok := own[f.Path]; !ok {
			continue
		}
		if allowed != nil {
			if _, ok := allowed[f.Path]; !ok {
				continue
			}
		}
		out = append(out, f)
	}
	return out, nil
}

func (m *Manager) buildOverlapNote(ctx context.Context, top, nowCommit string, peers []ConcurrentPeer) string {
	if len(peers) == 0 {
		return ""
	}
	var (
		lines      []string
		dirtyReady bool
		dirty      map[string]struct{}
	)
	for _, peer := range peers {
		peerTop, ok := m.RepoTop(ctx, peer.Cwd)
		if !ok || peerTop != top {
			continue
		}
		label := peerLabel(peer)
		if peer.Running {
			var files []string
			if peer.RunningBefore != "" {
				files, _ = DiffNames(ctx, top, peer.RunningBefore, nowCommit)
			}
			if len(files) > 0 {
				lines = append(lines, fmt.Sprintf("- %s is running now; since its turn began, these files changed here: %s.", label, formatFileList(files)))
			} else {
				lines = append(lines, fmt.Sprintf("- %s is running now; nothing has changed here since its turn began.", label))
			}
			continue
		}
		if len(peer.RecentFiles) == 0 {
			continue
		}
		if !dirtyReady {
			dirtyReady = true
			dirty = map[string]struct{}{}
			if names, err := DiffNames(ctx, top, "HEAD", nowCommit); err == nil {
				for _, name := range names {
					dirty[name] = struct{}{}
				}
			}
		}
		if len(dirty) == 0 {
			continue
		}
		var left []string
		for _, p := range peer.RecentFiles {
			if _, ok := dirty[p]; ok && !slices.Contains(left, p) {
				left = append(left, p)
			}
		}
		if len(left) > 0 {
			lines = append(lines, fmt.Sprintf("- %s left these files uncommitted: %s.", label, formatFileList(left)))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Other conversations work in this repository (%s):\n", top)
	for _, line := range lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString("Do not commit, revert, stash, or overwrite files the other conversations changed; coordinate or use a separate worktree if editing overlapping code.")
	return b.String()
}

func peerLabel(p ConcurrentPeer) string {
	title := strings.TrimSpace(p.Title)
	if title == "" {
		title = p.ConvKey
	}
	if p.Agent != "" {
		return fmt.Sprintf("%q (%s, %s)", title, p.ConvKey, p.Agent)
	}
	return fmt.Sprintf("%q (%s)", title, p.ConvKey)
}

func formatFileList(paths []string) string {
	if len(paths) <= overlapFilesShown {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:overlapFilesShown], ", "), len(paths)-overlapFilesShown)
}
