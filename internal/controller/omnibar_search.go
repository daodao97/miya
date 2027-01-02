package controller

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	catalog "miya/internal/agent/catalog"
	claude "miya/internal/agent/claude/native"
	"miya/internal/agent/claude/native/transcript"
	piagent "miya/internal/agent/pi"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/history"
	"miya/internal/chat/model"
	"miya/internal/memory"
	"miya/internal/textutil"
)

const (
	omnibarMaxDiskFiles    = 160
	omnibarMaxFileBytes    = 2 << 20 // 2 MiB safety cap per transcript
	omnibarSearchDeadline  = 180 * time.Millisecond
	omnibarMaxThreadHits   = 20
	omnibarMaxMemoryHits   = 6
	omnibarMaxCacheEntries = 400
)

type omnibarThreadCandidate struct {
	thread          model.Thread
	projectPath     string
	claudeConfigDir string
	piConfigDir     string
	codexHome       string
	agyGeminiDir    string
}

type omnibarProjectTarget struct {
	path string
	name string
}

type omnibarSnapshot struct {
	query      string
	limit      int
	candidates []omnibarThreadCandidate
	projects   []omnibarProjectTarget
	store      *memory.Store
}

type cachedOmnibarDoc struct {
	modTime   int64
	size      int64
	flat      string
	lower     string
	touchedAt int64
}

var (
	omnibarDocCacheMu sync.Mutex
	omnibarDocCache   = map[string]cachedOmnibarDoc{}

	codexSessionIdxMu   sync.Mutex
	codexSessionIdxAt   map[string]time.Time
	codexSessionIdxMap  map[string]map[string]string
)

// SearchOmnibarAsync searches unloaded on-disk conversation histories and
// shared memories off the UI thread and delivers the result via Dispatch.
func (c *Controller) SearchOmnibarAsync(query string, done func(appmodel.OmnibarSearchResult, error)) {
	if done == nil {
		return
	}
	trimmed := strings.TrimSpace(query)
	if len([]rune(trimmed)) < 2 {
		done(appmodel.OmnibarSearchResult{Query: trimmed}, nil)
		return
	}
	req := appmodel.OmnibarSearchRequest{Query: trimmed, Limit: omnibarMaxThreadHits}
	if c.Remote != nil {
		go func() {
			var resp appmodel.OmnibarSearchResult
			err := c.Remote.Call("searchOmnibar", req, &resp)
			c.Dispatch(func() { done(resp, err) })
		}()
		return
	}
	snap := c.captureOmnibarSnapshot(req)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), omnibarSearchDeadline)
		defer cancel()
		res := executeOmnibarSearch(ctx, snap)
		c.Dispatch(func() { done(res, nil) })
	}()
}

// PrepareOmnibarSearch prepares an async reply for the background service RPC.
func (c *Controller) PrepareOmnibarSearch(req appmodel.OmnibarSearchRequest) (async.Reply, error) {
	req.Query = strings.TrimSpace(req.Query)
	if len([]rune(req.Query)) < 2 {
		return func() (any, error) { return appmodel.OmnibarSearchResult{Query: req.Query}, nil }, nil
	}
	snap := c.captureOmnibarSnapshot(req)
	return func() (any, error) {
		ctx, cancel := context.WithTimeout(context.Background(), omnibarSearchDeadline)
		defer cancel()
		return executeOmnibarSearch(ctx, snap), nil
	}, nil
}

func (c *Controller) captureOmnibarSnapshot(req appmodel.OmnibarSearchRequest) omnibarSnapshot {
	limit := req.Limit
	if limit <= 0 || limit > omnibarMaxThreadHits {
		limit = omnibarMaxThreadHits
	}
	snap := omnibarSnapshot{
		query: req.Query,
		limit: limit,
	}
	if c.Memories() != nil {
		snap.store = c.Memories().Store
	}
	seenThread := map[int]bool{}
	seenProject := map[string]bool{}
	addProject := func(p, name string) {
		if p == "" || seenProject[p] {
			return
		}
		seenProject[p] = true
		snap.projects = append(snap.projects, omnibarProjectTarget{
			path: p,
			name: textutil.FirstNonEmpty(name, filepath.Base(p)),
		})
	}
	if c.Cwd != "" {
		addProject(c.Cwd, filepath.Base(c.Cwd))
	}
	for _, proj := range c.ThreadRefProjects() {
		addProject(proj.Path, proj.Name)
		for _, t := range proj.Threads {
			if t.ID == 0 || seenThread[t.ID] || len(t.Messages) > 0 || t.ServerID == "" {
				continue
			}
			seenThread[t.ID] = true
			cand := omnibarThreadCandidate{
				thread:      t,
				projectPath: textutil.FirstNonEmpty(t.Project, proj.Path),
			}
			pid := model.ThreadProfileID(t)
			switch model.ThreadAgent(t) {
			case catalog.Claude:
				cand.claudeConfigDir = c.claudeConfigDirForProfile(pid)
			case catalog.Pi:
				cand.piConfigDir = c.piSnapshotForProfile(pid).ConfigDir
			case catalog.Codex:
				cand.codexHome = c.codexHomeForProfile(pid)
			case catalog.Antigravity:
				cand.agyGeminiDir = c.antigravityGeminiDirForProfile(pid)
			}
			snap.candidates = append(snap.candidates, cand)
		}
	}
	sort.SliceStable(snap.candidates, func(i, j int) bool {
		return snap.candidates[i].thread.LastActivityAt > snap.candidates[j].thread.LastActivityAt
	})
	if len(snap.candidates) > omnibarMaxDiskFiles {
		snap.candidates = snap.candidates[:omnibarMaxDiskFiles]
	}
	return snap
}

func (c *Controller) codexHomeForProfile(profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		pid = c.DefaultProfileID(catalog.Codex)
	}
	if p, ok := c.Profiles.Find(pid); ok && p.Agent == catalog.Codex {
		if dir, err := profile.ResolveHomeDir(p); err == nil && dir != "" {
			return dir
		}
		if dir := profile.EnvValue(profile.MapToEnv(p.Env), "CODEX_HOME"); dir != "" {
			return dir
		}
	}
	if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".codex")
	}
	return ""
}

func (c *Controller) antigravityGeminiDirForProfile(profileID string) string {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		pid = c.DefaultProfileID(catalog.Antigravity)
	}
	if p, ok := c.Profiles.Find(pid); ok && p.Agent == catalog.Antigravity {
		if dir, err := profile.ResolveHomeDir(p); err == nil && dir != "" {
			return dir
		}
		if dir := profile.EnvValue(profile.MapToEnv(p.Env), "ANTIGRAVITY_GEMINI_DIR"); dir != "" {
			return dir
		}
	}
	if env := strings.TrimSpace(os.Getenv("ANTIGRAVITY_GEMINI_DIR")); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".gemini")
	}
	return ""
}

func executeOmnibarSearch(ctx context.Context, snap omnibarSnapshot) appmodel.OmnibarSearchResult {
	res := appmodel.OmnibarSearchResult{Query: snap.query}
	queryLower := strings.ToLower(strings.TrimSpace(snap.query))
	if queryLower == "" {
		return res
	}
	if snap.store != nil {
		res.Memories = searchOmnibarMemories(snap.store, snap.projects, queryLower, omnibarMaxMemoryHits)
	}
	for _, cand := range snap.candidates {
		if ctx.Err() != nil || len(res.Threads) >= snap.limit {
			break
		}
		if snippet := searchCandidateDiskHistory(cand, queryLower); snippet != "" {
			res.Threads = append(res.Threads, appmodel.OmnibarThreadHit{
				ThreadID: cand.thread.ID,
				Snippet:  snippet,
				Source:   "disk",
			})
		}
	}
	return res
}

func searchOmnibarMemories(store *memory.Store, projects []omnibarProjectTarget, queryLower string, limit int) []appmodel.OmnibarMemoryHit {
	if store == nil || limit <= 0 {
		return nil
	}
	type scopeTarget struct {
		scope       memory.Scope
		projectName string
	}
	targets := []scopeTarget{{scope: memory.UserScope()}}
	maxProjects := min(len(projects), 12)
	for i := 0; i < maxProjects; i++ {
		if sc, err := memory.ProjectScope(projects[i].path); err == nil {
			targets = append(targets, scopeTarget{scope: sc, projectName: projects[i].name})
		}
	}
	seenID := map[string]bool{}
	var hits []appmodel.OmnibarMemoryHit
	for _, target := range targets {
		entries, _, _, err := store.List(target.scope)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.State != memory.EntryActive || seenID[e.ID] {
				continue
			}
			flat := strings.Join(strings.Fields(e.Content), " ")
			if flat == "" {
				continue
			}
			snippet := extractOmnibarSnippet(flat, queryLower)
			if snippet == "" && !allTokensMatch(strings.ToLower(e.TaskKey+" "+flat), strings.Fields(queryLower)) {
				continue
			}
			if snippet == "" {
				snippet = trimOmnibarSnippet(flat, 84)
			}
			seenID[e.ID] = true
			hits = append(hits, appmodel.OmnibarMemoryHit{
				ID:          e.ID,
				Scope:       target.scope.Kind,
				Project:     target.scope.ProjectPath,
				ProjectName: target.projectName,
				Kind:        e.Kind,
				Content:     flat,
				Snippet:     snippet,
			})
			if len(hits) >= limit {
				return hits
			}
		}
	}
	return hits
}

func searchCandidateDiskHistory(cand omnibarThreadCandidate, queryLower string) string {
	t := cand.thread
	if t.AgentDevice.ID != "" {
		msgs, _, err := history.LoadPaired(t)
		if err != nil || len(msgs) == 0 {
			return ""
		}
		return matchMessagesOmnibarSnippet(msgs, queryLower)
	}
	switch model.ThreadAgent(t) {
	case catalog.Claude:
		if p := transcript.FindIn(cand.claudeConfigDir, cand.projectPath, t.ServerID); p != "" {
			if snippet := searchTranscriptFile(p, queryLower, parseClaudeTranscriptText); snippet != "" {
				return snippet
			}
		}
		if p := claude.HistoryPathFor(model.ThreadProfileID(t), t.ServerID); p != "" {
			return searchTranscriptFile(p, queryLower, parseMiyaThreadJSONText)
		}
	case catalog.Pi:
		if p := pinative.HistoryPathFor(model.ThreadProfileID(t), t.ServerID); p != "" {
			if snippet := searchTranscriptFile(p, queryLower, parsePiRecordText); snippet != "" {
				return snippet
			}
		}
		if msgs, err := piagent.HistoryIn(model.ThreadProfileID(t), cand.piConfigDir, cand.projectPath, t.ServerID); err == nil && len(msgs) > 0 {
			return matchMessagesOmnibarSnippet(msgs, queryLower)
		}
	case catalog.Codex:
		if p := findCodexSessionFile(cand.codexHome, t.ServerID); p != "" {
			return searchTranscriptFile(p, queryLower, parseCodexSessionJSONLText)
		}
	case catalog.Antigravity:
		if p := findAntigravityTranscriptFile(cand.agyGeminiDir, t.ServerID); p != "" {
			return searchTranscriptFile(p, queryLower, parseAntigravityJSONLText)
		}
	}
	return ""
}

func searchTranscriptFile(path, queryLower string, extract func(path string, raw []byte) string) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return ""
	}
	modNano, size := info.ModTime().UnixNano(), info.Size()

	omnibarDocCacheMu.Lock()
	if cached, ok := omnibarDocCache[path]; ok && cached.modTime == modNano && cached.size == size {
		cached.touchedAt = time.Now().UnixNano()
		omnibarDocCache[path] = cached
		omnibarDocCacheMu.Unlock()
		return extractOmnibarSnippetFromPair(cached.flat, cached.lower, queryLower)
	}
	omnibarDocCacheMu.Unlock()

	raw, err := readBoundedFile(path, omnibarMaxFileBytes)
	if err != nil || len(raw) == 0 {
		return ""
	}
	// Fast pre-check before JSON parsing when file isn't cached yet.
	tokens := strings.Fields(queryLower)
	if !allTokensMatch(strings.ToLower(string(raw)), tokens) {
		return ""
	}
	flat := strings.Join(strings.Fields(extract(path, raw)), " ")
	if flat == "" {
		return ""
	}
	lower := strings.ToLower(flat)
	storeCachedOmnibarDoc(path, cachedOmnibarDoc{
		modTime:   modNano,
		size:      size,
		flat:      flat,
		lower:     lower,
		touchedAt: time.Now().UnixNano(),
	})
	return extractOmnibarSnippetFromPair(flat, lower, queryLower)
}

func storeCachedOmnibarDoc(path string, doc cachedOmnibarDoc) {
	omnibarDocCacheMu.Lock()
	defer omnibarDocCacheMu.Unlock()
	if len(omnibarDocCache) >= omnibarMaxCacheEntries {
		var oldestKey string
		var oldestTime int64
		for k, v := range omnibarDocCache {
			if oldestKey == "" || v.touchedAt < oldestTime {
				oldestKey, oldestTime = k, v.touchedAt
			}
		}
		if oldestKey != "" {
			delete(omnibarDocCache, oldestKey)
		}
	}
	omnibarDocCache[path] = doc
}

func readBoundedFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func parseClaudeTranscriptText(path string, _ []byte) string {
	msgs, err := transcript.Parse(path)
	if err != nil {
		return ""
	}
	return joinConversationMessagesText(msgs)
}

func parseMiyaThreadJSONText(_ string, raw []byte) string {
	var stored model.Thread
	if json.Unmarshal(raw, &stored) != nil {
		return ""
	}
	return joinConversationMessagesText(stored.Messages)
}

func parsePiRecordText(_ string, raw []byte) string {
	var rec pinative.Record
	if json.Unmarshal(raw, &rec) != nil {
		return ""
	}
	return joinConversationMessagesText(rec.Thread.Messages)
}

func parseCodexSessionJSONLText(_ string, raw []byte) string {
	var b strings.Builder
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		line := sc.Bytes()
		var item struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Message string `json:"message"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &item) != nil {
			continue
		}
		if item.Payload.Message != "" {
			b.WriteString(item.Payload.Message)
			b.WriteByte(' ')
		}
		if item.Payload.Role == "user" || item.Payload.Role == "assistant" {
			for _, part := range item.Payload.Content {
				if part.Text != "" {
					b.WriteString(part.Text)
					b.WriteByte(' ')
				}
			}
		}
	}
	return b.String()
}

func parseAntigravityJSONLText(_ string, raw []byte) string {
	var b strings.Builder
	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		var step struct {
			Content string `json:"content"`
		}
		if json.Unmarshal(sc.Bytes(), &step) != nil {
			continue
		}
		if step.Content != "" {
			b.WriteString(step.Content)
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func findCodexSessionFile(codexHome, serverID string) string {
	if codexHome == "" || serverID == "" {
		return ""
	}
	sessionsRoot := filepath.Join(codexHome, "sessions")
	codexSessionIdxMu.Lock()
	if codexSessionIdxAt == nil {
		codexSessionIdxAt = map[string]time.Time{}
		codexSessionIdxMap = map[string]map[string]string{}
	}
	idx := codexSessionIdxMap[sessionsRoot]
	fresh := time.Since(codexSessionIdxAt[sessionsRoot]) < 30*time.Second
	if fresh && idx != nil {
		p := idx[serverID]
		codexSessionIdxMu.Unlock()
		return p
	}
	codexSessionIdxMu.Unlock()

	built := map[string]string{}
	_ = filepath.WalkDir(sessionsRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		name := strings.TrimSuffix(d.Name(), ".jsonl")
		built[name] = path
		// Codex filenames look like rollout-2026-01-01T00-00-00-<uuid>.jsonl
		if idx := strings.LastIndex(name, "-"); idx > 0 {
			// Also match suffix by scanning common UUID length (36 chars).
			if len(name) >= 36 {
				built[name[len(name)-36:]] = path
			}
		}
		return nil
	})
	codexSessionIdxMu.Lock()
	codexSessionIdxMap[sessionsRoot] = built
	codexSessionIdxAt[sessionsRoot] = time.Now()
	p := built[serverID]
	codexSessionIdxMu.Unlock()
	return p
}

func findAntigravityTranscriptFile(geminiDir, serverID string) string {
	if geminiDir == "" || serverID == "" || strings.ContainsAny(serverID, `/\`) || strings.Contains(serverID, "..") {
		return ""
	}
	candidates := []string{
		filepath.Join(geminiDir, "antigravity-cli", "brain", serverID, ".system_generated", "logs", "transcript_full.jsonl"),
		filepath.Join(geminiDir, "brain", serverID, ".system_generated", "logs", "transcript_full.jsonl"),
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			return p
		}
	}
	return ""
}

func joinConversationMessagesText(msgs []model.Message) string {
	var b strings.Builder
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		text := strings.TrimSpace(m.Content)
		if text == "" {
			continue
		}
		b.WriteString(text)
		b.WriteByte(' ')
	}
	return b.String()
}

func matchMessagesOmnibarSnippet(msgs []model.Message, queryLower string) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		flat := strings.Join(strings.Fields(m.Content), " ")
		if snippet := extractOmnibarSnippet(flat, queryLower); snippet != "" {
			return snippet
		}
	}
	return ""
}

func allTokensMatch(lower string, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		if !strings.Contains(lower, tok) {
			return false
		}
	}
	return true
}

func extractOmnibarSnippet(flat, queryLower string) string {
	if flat == "" || queryLower == "" {
		return ""
	}
	return extractOmnibarSnippetFromPair(flat, strings.ToLower(flat), queryLower)
}

func extractOmnibarSnippetFromPair(flat, lower, queryLower string) string {
	anchor := queryLower
	idx := strings.Index(lower, queryLower)
	if idx < 0 {
		tokens := strings.Fields(queryLower)
		if !allTokensMatch(lower, tokens) {
			return ""
		}
		// Anchor around the longest matched token for highest relevance.
		anchor = tokens[0]
		for _, tok := range tokens[1:] {
			if len(tok) > len(anchor) {
				anchor = tok
			}
		}
		idx = strings.Index(lower, anchor)
		if idx < 0 {
			return ""
		}
	}
	runes := []rune(flat)
	startRune := len([]rune(lower[:idx]))
	if startRune > len(runes) {
		startRune = len(runes)
	}
	from := max(0, startRune-24)
	to := min(len(runes), startRune+len([]rune(anchor))+56)
	snippet := string(runes[from:to])
	if from > 0 {
		snippet = "…" + snippet
	}
	if to < len(runes) {
		snippet += "…"
	}
	return snippet
}

func trimOmnibarSnippet(flat string, maxRunes int) string {
	runes := []rune(flat)
	if len(runes) <= maxRunes {
		return flat
	}
	return string(runes[:maxRunes]) + "…"
}
