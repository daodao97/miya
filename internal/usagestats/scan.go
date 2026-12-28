package usagestats

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/appdir"
	"miya/internal/fsutil"
)

// Sources configures which agent directories are scanned. Empty fields fall
// back to default local directories plus configured Miya profiles.
type Sources struct {
	ClaudeDirs      []string
	CodexDirs       []string
	PiDirs          []string
	AntigravityDirs []string
	CachePath       string
}

// DefaultSources collects the native default directories and all unique
// profile directories configured in Miya.
func DefaultSources() Sources {
	var src Sources
	addUnique := func(dst *[]string, dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		for _, existing := range *dst {
			if existing == clean {
				return
			}
		}
		*dst = append(*dst, clean)
	}

	home, _ := os.UserHomeDir()
	// Default native directories.
	if d := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); d != "" {
		addUnique(&src.ClaudeDirs, d)
	} else if home != "" {
		addUnique(&src.ClaudeDirs, filepath.Join(home, ".claude"))
	}
	if d := strings.TrimSpace(os.Getenv("CODEX_HOME")); d != "" {
		addUnique(&src.CodexDirs, d)
	} else if home != "" {
		addUnique(&src.CodexDirs, filepath.Join(home, ".codex"))
	}
	if d := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); d != "" {
		addUnique(&src.PiDirs, d)
	} else if home != "" {
		addUnique(&src.PiDirs, filepath.Join(home, ".pi", "agent"))
	}
	if d := strings.TrimSpace(os.Getenv("ANTIGRAVITY_GEMINI_DIR")); d != "" {
		addUnique(&src.AntigravityDirs, d)
	} else if home != "" {
		addUnique(&src.AntigravityDirs, filepath.Join(home, ".gemini"))
	}

	// Include any custom profiles configured in Miya.
	if cfg, err := profile.Load(); err == nil {
		for _, p := range cfg.Profiles {
			dir, err := profile.EffectiveHomeDir(p)
			if err != nil || dir == "" {
				continue
			}
			switch catalog.Normalize(p.Agent) {
			case catalog.Claude:
				addUnique(&src.ClaudeDirs, dir)
			case catalog.Codex:
				addUnique(&src.CodexDirs, dir)
			case catalog.Pi:
				addUnique(&src.PiDirs, dir)
			case catalog.Antigravity:
				addUnique(&src.AntigravityDirs, dir)
			}
		}
	}

	if d := appdir.Dir(); d != "" {
		src.CachePath = filepath.Join(d, "usage-stats-cache.json")
	}
	return src
}

// event is one normalized API response record extracted from a session file.
type event struct {
	DedupKey        string `json:"k,omitempty"`
	Date            string `json:"d"`
	Agent           string `json:"a"`
	Model           string `json:"m"`
	Input           int64  `json:"i,omitempty"`
	CacheRead       int64  `json:"r,omitempty"`
	CacheWrite      int64  `json:"w,omitempty"`
	CacheWrite1h    int64  `json:"w1,omitempty"`
	Output          int64  `json:"o,omitempty"`
	Reasoning       int64  `json:"t,omitempty"`
	ReportedCostUSD float64 `json:"c,omitempty"`
}

func (e event) totalTokens() int64 {
	return e.Input + e.CacheRead + e.CacheWrite + e.Output
}

type cachedFile struct {
	Size    int64   `json:"size"`
	ModNano int64   `json:"modNano"`
	Agent   string  `json:"agent"`
	Events  []event `json:"events,omitempty"`
}

const cacheVersion = 1

type diskCache struct {
	Version int                   `json:"version"`
	Files   map[string]cachedFile `json:"files"`
}

var (
	memCacheMu sync.Mutex
	memCaches  = map[string]map[string]cachedFile{}
)

type scanJob struct {
	agent   string
	path    string
	size    int64
	modNano int64
}

// ScanLocal scans all default local agent session directories and returns an
// aggregated Report.
func ScanLocal(ctx context.Context) Report {
	return Scan(ctx, DefaultSources())
}

// Scan scans all session files under src, reusing cached per-file parses for
// unchanged files.
func Scan(ctx context.Context, src Sources) Report {
	if ctx == nil {
		ctx = context.Background()
	}
	prices := DefaultPriceBook(src.PiDirs...)
	jobs := discoverJobs(src)

	cache := loadCache(src.CachePath)
	nextCache := make(map[string]cachedFile, len(jobs))

	var toParse []scanJob
	for _, job := range jobs {
		if entry, ok := cache[job.path]; ok && entry.Size == job.size && entry.ModNano == job.modNano && entry.Agent == job.agent {
			nextCache[job.path] = entry
		} else {
			toParse = append(toParse, job)
		}
	}

	// Parse changed/new files concurrently.
	type parseResult struct {
		job    scanJob
		events []event
		ok     bool
	}
	results := make([]parseResult, len(toParse))
	if len(toParse) > 0 {
		workers := runtime.GOMAXPROCS(0)
		if workers > 6 {
			workers = 6
		}
		if workers < 1 {
			workers = 1
		}
		if workers > len(toParse) {
			workers = len(toParse)
		}
		ch := make(chan int, len(toParse))
		for i := range toParse {
			ch <- i
		}
		close(ch)
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for idx := range ch {
					if ctx.Err() != nil {
						return
					}
					job := toParse[idx]
					evs, ok := parseFile(job.agent, job.path)
					results[idx] = parseResult{job: job, events: evs, ok: ok}
				}
			}()
		}
		wg.Wait()
	}

	skipped := 0
	dirty := len(nextCache) != len(cache)
	for _, res := range results {
		if !res.ok {
			skipped++
			continue
		}
		dirty = true
		nextCache[res.job.path] = cachedFile{
			Size:    res.job.size,
			ModNano: res.job.modNano,
			Agent:   res.job.agent,
			Events:  res.events,
		}
	}
	if dirty && ctx.Err() == nil {
		saveCache(src.CachePath, nextCache)
	}

	// Deduplicate across all files (e.g. forked sessions or streaming block repeats).
	// Sort paths deterministically so ties resolve identically across runs.
	paths := make([]string, 0, len(nextCache))
	for p := range nextCache {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	deduped := make(map[string]event)
	var unkeyed []event
	for _, p := range paths {
		entry := nextCache[p]
		for _, ev := range entry.Events {
			if ev.DedupKey == "" {
				unkeyed = append(unkeyed, ev)
				continue
			}
			key := ev.Agent + "|" + ev.DedupKey
			if prev, exists := deduped[key]; !exists || preferEvent(ev, prev) {
				deduped[key] = ev
			}
		}
	}

	type bucketKey struct {
		date, agent, model string
	}
	buckets := make(map[bucketKey]*Bucket)
	addEvent := func(ev event) {
		if ev.totalTokens() <= 0 {
			return
		}
		counts := TokenCounts{
			InputTokens:        ev.Input,
			CacheReadTokens:    ev.CacheRead,
			CacheWriteTokens:   ev.CacheWrite,
			CacheWrite1hTokens: ev.CacheWrite1h,
			OutputTokens:       ev.Output,
			ReasoningTokens:    ev.Reasoning,
			Requests:           1,
		}
		cost, saved, priced := prices.EstimateCost(ev.Model, counts)
		if ev.ReportedCostUSD > 0 {
			cost = ev.ReportedCostUSD
			priced = true
		}
		counts.CostUSD = cost
		counts.CacheSavedUSD = saved

		bk := bucketKey{date: ev.Date, agent: ev.Agent, model: ev.Model}
		b := buckets[bk]
		if b == nil {
			b = &Bucket{Date: ev.Date, Agent: ev.Agent, Model: ev.Model, Priced: priced}
			buckets[bk] = b
		}
		b.Counts.Add(counts)
		if priced {
			b.Priced = true
		}
	}

	for _, ev := range deduped {
		addEvent(ev)
	}
	for _, ev := range unkeyed {
		addEvent(ev)
	}

	out := make([]Bucket, 0, len(buckets))
	for _, b := range buckets {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		if out[i].Agent != out[j].Agent {
			return out[i].Agent < out[j].Agent
		}
		return out[i].Model < out[j].Model
	})

	report := Report{
		GeneratedAt:   time.Now(),
		FilesScanned:  len(nextCache),
		FilesSkipped:  skipped,
		Buckets:       out,
		PricingLoaded: len(prices.exact) > 0,
	}
	if ctx.Err() == nil && skipped == 0 {
		src.saveReport(report)
	}
	return report
}

func preferEvent(candidate, prev event) bool {
	if candidate.Output != prev.Output {
		return candidate.Output > prev.Output
	}
	if candidate.totalTokens() != prev.totalTokens() {
		return candidate.totalTokens() > prev.totalTokens()
	}
	return candidate.ReportedCostUSD > prev.ReportedCostUSD
}

func discoverJobs(src Sources) []scanJob {
	seen := make(map[string]bool)
	var jobs []scanJob

	addFile := func(agent, path string, info fs.FileInfo) {
		if info == nil || info.IsDir() || info.Size() == 0 {
			return
		}
		clean := filepath.Clean(path)
		if seen[clean] {
			return
		}
		seen[clean] = true
		jobs = append(jobs, scanJob{
			agent:   agent,
			path:    clean,
			size:    info.Size(),
			modNano: info.ModTime().UnixNano(),
		})
	}

	walkJSONL := func(agent, root string) {
		if root == "" {
			return
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			if info, err := d.Info(); err == nil {
				addFile(agent, path, info)
			}
			return nil
		})
	}

	for _, dir := range src.ClaudeDirs {
		walkJSONL(catalog.Claude, filepath.Join(dir, "projects"))
	}
	for _, dir := range src.CodexDirs {
		walkJSONL(catalog.Codex, filepath.Join(dir, "sessions"))
		walkJSONL(catalog.Codex, filepath.Join(dir, "archived_sessions"))
	}
	for _, dir := range src.PiDirs {
		walkJSONL(catalog.Pi, filepath.Join(dir, "sessions"))
	}
	for _, dir := range src.AntigravityDirs {
		brainDir := filepath.Join(dir, "antigravity-cli", "brain")
		entries, err := os.ReadDir(brainDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p := filepath.Join(brainDir, e.Name(), ".system_generated", "logs", "transcript.jsonl")
			if info, err := os.Stat(p); err == nil {
				addFile(catalog.Antigravity, p, info)
			}
		}
	}
	return jobs
}

func loadCache(path string) map[string]cachedFile {
	if path == "" {
		return nil
	}
	memCacheMu.Lock()
	if m, ok := memCaches[path]; ok {
		out := make(map[string]cachedFile, len(m))
		for k, v := range m {
			out[k] = v
		}
		memCacheMu.Unlock()
		return out
	}
	memCacheMu.Unlock()

	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var dc diskCache
	if json.Unmarshal(data, &dc) != nil || dc.Version != cacheVersion || dc.Files == nil {
		return nil
	}
	memCacheMu.Lock()
	memCaches[path] = dc.Files
	memCacheMu.Unlock()
	return dc.Files
}

func saveCache(path string, files map[string]cachedFile) {
	if path == "" {
		return
	}
	copied := make(map[string]cachedFile, len(files))
	for k, v := range files {
		copied[k] = v
	}
	memCacheMu.Lock()
	memCaches[path] = copied
	memCacheMu.Unlock()

	_ = fsutil.WritePrivateJSON(path, diskCache{
		Version: cacheVersion,
		Files:   copied,
	})
}

func parseFile(agent, path string) ([]event, bool) {
	switch agent {
	case catalog.Claude:
		return parseClaudeFile(path)
	case catalog.Codex:
		return parseCodexFile(path)
	case catalog.Pi:
		return parsePiFile(path)
	case catalog.Antigravity:
		return parseAntigravityFile(path)
	default:
		return nil, false
	}
}

func forEachLine(path string, fn func(line []byte)) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256<<10)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimSpace(line)
			if len(line) > 0 {
				fn(line)
			}
		}
		if err != nil {
			return err == io.EOF
		}
	}
}

func localDayFromTimestamp(raw string, fallback time.Time) string {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			return t.In(time.Local).Format("2006-01-02")
		}
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t.In(time.Local).Format("2006-01-02")
		}
	}
	if !fallback.IsZero() {
		return fallback.In(time.Local).Format("2006-01-02")
	}
	return ""
}

func fileModTime(path string) time.Time {
	if info, err := os.Stat(path); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}

// --- Claude Code parser ---

type claudeLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	RequestID string `json:"requestId"`
	Message   *struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreation            *struct {
				Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
				Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
			OutputTokensDetails *struct {
				ThinkingTokens int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
	} `json:"message"`
}

var (
	needleAssistant = []byte(`"assistant"`)
	needleUsage     = []byte(`"usage"`)
)

func parseClaudeFile(path string) ([]event, bool) {
	modTime := fileModTime(path)
	byKey := make(map[string]event)
	var unkeyed []event
	ok := forEachLine(path, func(line []byte) {
		if !bytes.Contains(line, needleUsage) || !bytes.Contains(line, needleAssistant) {
			return
		}
		var rec claudeLine
		if json.Unmarshal(line, &rec) != nil || rec.Type != "assistant" || rec.Message == nil || rec.Message.Usage == nil {
			return
		}
		model := strings.TrimSpace(rec.Message.Model)
		if model == "" || model == "<synthetic>" {
			return
		}
		u := rec.Message.Usage
		if u.InputTokens <= 0 && u.CacheReadInputTokens <= 0 && u.CacheCreationInputTokens <= 0 && u.OutputTokens <= 0 {
			return
		}
		var cw1h int64
		if u.CacheCreation != nil {
			cw1h = u.CacheCreation.Ephemeral1h
		}
		var reasoning int64
		if u.OutputTokensDetails != nil {
			reasoning = u.OutputTokensDetails.ThinkingTokens
		}
		dedup := strings.TrimSpace(rec.Message.ID)
		if dedup == "" {
			dedup = strings.TrimSpace(rec.RequestID)
		}
		ev := event{
			DedupKey:     dedup,
			Date:         localDayFromTimestamp(rec.Timestamp, modTime),
			Agent:        catalog.Claude,
			Model:        model,
			Input:        maxInt64(0, u.InputTokens),
			CacheRead:    maxInt64(0, u.CacheReadInputTokens),
			CacheWrite:   maxInt64(0, u.CacheCreationInputTokens),
			CacheWrite1h: maxInt64(0, cw1h),
			Output:       maxInt64(0, u.OutputTokens),
			Reasoning:    maxInt64(0, reasoning),
		}
		if dedup == "" {
			unkeyed = append(unkeyed, ev)
			return
		}
		if prev, exists := byKey[dedup]; !exists || preferEvent(ev, prev) {
			byKey[dedup] = ev
		}
	})
	if !ok {
		return nil, false
	}
	out := make([]event, 0, len(byKey)+len(unkeyed))
	for _, ev := range byKey {
		out = append(out, ev)
	}
	out = append(out, unkeyed...)
	return out, true
}

// --- Codex parser ---

type codexLine struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}

type codexTokenUsageRecord struct {
	ResponseID string `json:"response_id"`
	Model      string `json:"model"`
	Usage      *struct {
		InputTokens           int64 `json:"input_tokens"`
		CachedInputTokens     int64 `json:"cached_input_tokens"`
		CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
		OutputTokens          int64 `json:"output_tokens"`
		ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
		TotalTokens           int64 `json:"total_tokens"`
	} `json:"usage"`
}

type codexTurnContext struct {
	Model string `json:"model"`
}

type codexEventMsg struct {
	Type string `json:"type"`
	Info *struct {
		Total *codexUsageBlock `json:"total_token_usage"`
		Last  *codexUsageBlock `json:"last_token_usage"`
	} `json:"info"`
}

type codexUsageBlock struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

var (
	needleCodexRecord  = []byte(`"token_usage_record"`)
	needleCodexContext = []byte(`"turn_context"`)
	needleCodexCount   = []byte(`"token_count"`)
)

func parseCodexFile(path string) ([]event, bool) {
	modTime := fileModTime(path)
	var modern []event
	var fallback []event
	curModel := ""
	var prevTotal codexUsageBlock
	hasPrevTotal := false

	ok := forEachLine(path, func(line []byte) {
		isRec := bytes.Contains(line, needleCodexRecord)
		isCtx := !isRec && bytes.Contains(line, needleCodexContext)
		isCnt := !isRec && !isCtx && bytes.Contains(line, needleCodexCount)
		if !isRec && !isCtx && !isCnt {
			return
		}
		var env codexLine
		if json.Unmarshal(line, &env) != nil {
			return
		}
		switch env.Type {
		case "turn_context":
			var ctx codexTurnContext
			if json.Unmarshal(env.Payload, &ctx) == nil && strings.TrimSpace(ctx.Model) != "" {
				curModel = strings.TrimSpace(ctx.Model)
			}
		case "token_usage_record":
			var rec codexTokenUsageRecord
			if json.Unmarshal(env.Payload, &rec) != nil || rec.Usage == nil {
				return
			}
			model := strings.TrimSpace(rec.Model)
			if model == "" {
				model = curModel
			}
			if model == "" {
				return
			}
			u := rec.Usage
			uncached, cacheRead, cacheWrite := splitCodexInput(u.InputTokens, u.CachedInputTokens, u.CacheWriteInputTokens)
			if uncached+cacheRead+cacheWrite+u.OutputTokens <= 0 {
				return
			}
			modern = append(modern, event{
				DedupKey:   strings.TrimSpace(rec.ResponseID),
				Date:       localDayFromTimestamp(env.Timestamp, modTime),
				Agent:      catalog.Codex,
				Model:      model,
				Input:      uncached,
				CacheRead:  cacheRead,
				CacheWrite: cacheWrite,
				Output:     maxInt64(0, u.OutputTokens),
				Reasoning:  maxInt64(0, u.ReasoningOutputTokens),
			})
		case "event_msg":
			if len(modern) > 0 {
				return
			}
			var msg codexEventMsg
			if json.Unmarshal(env.Payload, &msg) != nil || msg.Type != "token_count" || msg.Info == nil {
				return
			}
			if msg.Info.Total != nil {
				cur := *msg.Info.Total
				if hasPrevTotal && cur == prevTotal {
					return
				}
				var delta codexUsageBlock
				if !hasPrevTotal || cur.TotalTokens < prevTotal.TotalTokens {
					if msg.Info.Last != nil {
						delta = *msg.Info.Last
					} else {
						delta = cur
					}
				} else {
					delta = codexUsageBlock{
						InputTokens:           maxInt64(0, cur.InputTokens-prevTotal.InputTokens),
						CachedInputTokens:     maxInt64(0, cur.CachedInputTokens-prevTotal.CachedInputTokens),
						CacheWriteInputTokens: maxInt64(0, cur.CacheWriteInputTokens-prevTotal.CacheWriteInputTokens),
						OutputTokens:          maxInt64(0, cur.OutputTokens-prevTotal.OutputTokens),
						ReasoningOutputTokens: maxInt64(0, cur.ReasoningOutputTokens-prevTotal.ReasoningOutputTokens),
					}
				}
				prevTotal = cur
				hasPrevTotal = true
				model := curModel
				if model == "" {
					model = "codex"
				}
				uncached, cacheRead, cacheWrite := splitCodexInput(delta.InputTokens, delta.CachedInputTokens, delta.CacheWriteInputTokens)
				if uncached+cacheRead+cacheWrite+delta.OutputTokens <= 0 {
					return
				}
				fallback = append(fallback, event{
					Date:       localDayFromTimestamp(env.Timestamp, modTime),
					Agent:      catalog.Codex,
					Model:      model,
					Input:      uncached,
					CacheRead:  cacheRead,
					CacheWrite: cacheWrite,
					Output:     maxInt64(0, delta.OutputTokens),
					Reasoning:  maxInt64(0, delta.ReasoningOutputTokens),
				})
			}
		}
	})
	if !ok {
		return nil, false
	}
	if len(modern) > 0 {
		return modern, true
	}
	return fallback, true
}

// splitCodexInput converts Codex's input_tokens (which includes cached_input_tokens)
// into normalized (uncachedInput, cacheRead, cacheWrite).
func splitCodexInput(inputTokens, cachedTokens, cacheWriteTokens int64) (uncached, cacheRead, cacheWrite int64) {
	cacheRead = maxInt64(0, cachedTokens)
	cacheWrite = maxInt64(0, cacheWriteTokens)
	uncached = inputTokens - cacheRead - cacheWrite
	if uncached < 0 {
		uncached = maxInt64(0, inputTokens-cacheRead)
	}
	return uncached, cacheRead, cacheWrite
}

// --- Pi parser ---

type piLine struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Message   *struct {
		Role      string `json:"role"`
		Model     string `json:"model"`
		Timestamp int64  `json:"timestamp"`
		Usage     *struct {
			Input        int64 `json:"input"`
			Output       int64 `json:"output"`
			CacheRead    int64 `json:"cacheRead"`
			CacheWrite   int64 `json:"cacheWrite"`
			CacheWrite1h int64 `json:"cacheWrite1h"`
			Reasoning    int64 `json:"reasoning"`
			Cost         *struct {
				Total float64 `json:"total"`
			} `json:"cost"`
		} `json:"usage"`
	} `json:"message"`
}

func parsePiFile(path string) ([]event, bool) {
	modTime := fileModTime(path)
	var out []event
	ok := forEachLine(path, func(line []byte) {
		if !bytes.Contains(line, needleUsage) {
			return
		}
		var rec piLine
		if json.Unmarshal(line, &rec) != nil || rec.Type != "message" || rec.Message == nil || rec.Message.Role != "assistant" || rec.Message.Usage == nil {
			return
		}
		model := strings.TrimSpace(rec.Message.Model)
		if model == "" {
			return
		}
		u := rec.Message.Usage
		if u.Input <= 0 && u.CacheRead <= 0 && u.CacheWrite <= 0 && u.Output <= 0 {
			return
		}
		ts := modTime
		if rec.Message.Timestamp > 0 {
			ts = time.UnixMilli(rec.Message.Timestamp)
		}
		date := localDayFromTimestamp(rec.Timestamp, ts)
		dedup := ""
		if rec.ID != "" {
			dedup = rec.Timestamp + "|" + rec.ID + "|" + model
		}
		var cost float64
		if u.Cost != nil && u.Cost.Total > 0 {
			cost = u.Cost.Total
		}
		out = append(out, event{
			DedupKey:        dedup,
			Date:            date,
			Agent:           catalog.Pi,
			Model:           model,
			Input:           maxInt64(0, u.Input),
			CacheRead:       maxInt64(0, u.CacheRead),
			CacheWrite:      maxInt64(0, u.CacheWrite),
			CacheWrite1h:    maxInt64(0, u.CacheWrite1h),
			Output:          maxInt64(0, u.Output),
			Reasoning:       maxInt64(0, u.Reasoning),
			ReportedCostUSD: cost,
		})
	})
	if !ok {
		return nil, false
	}
	return out, true
}

// --- Antigravity parser ---

type antigravityLine struct {
	StepIndex           int    `json:"step_index"`
	CreatedAt           string `json:"created_at"`
	Model               string `json:"model"`
	InputTokens         int64  `json:"input_tokens"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
	OutputTokens        int64  `json:"output_tokens"`
	ThinkingTokens      int64  `json:"thinking_tokens"`
}

var needleInputTokens = []byte(`"input_tokens"`)

func parseAntigravityFile(path string) ([]event, bool) {
	modTime := fileModTime(path)
	// path is .../<brain-id>/.system_generated/logs/transcript.jsonl
	convID := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
	var out []event
	ok := forEachLine(path, func(line []byte) {
		if !bytes.Contains(line, needleInputTokens) {
			return
		}
		var rec antigravityLine
		if json.Unmarshal(line, &rec) != nil {
			return
		}
		model := strings.TrimSpace(rec.Model)
		if model == "" {
			return
		}
		if rec.InputTokens <= 0 && rec.CacheReadTokens <= 0 && rec.CacheCreationTokens <= 0 && rec.OutputTokens <= 0 {
			return
		}
		dedup := convID + "|" + strconv.Itoa(rec.StepIndex) + "|" + rec.CreatedAt
		out = append(out, event{
			DedupKey:   dedup,
			Date:       localDayFromTimestamp(rec.CreatedAt, modTime),
			Agent:      catalog.Antigravity,
			Model:      model,
			Input:      maxInt64(0, rec.InputTokens),
			CacheRead:  maxInt64(0, rec.CacheReadTokens),
			CacheWrite: maxInt64(0, rec.CacheCreationTokens),
			Output:     maxInt64(0, rec.OutputTokens),
			Reasoning:  maxInt64(0, rec.ThinkingTokens),
		})
	})
	if !ok {
		return nil, false
	}
	return out, true
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
