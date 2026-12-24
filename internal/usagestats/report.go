// Package usagestats aggregates local token usage, prompt cache efficiency,
// daily activity heatmaps, and estimated USD API costs across Miya's agents
// (Claude Code, Codex, Pi, and Antigravity).
package usagestats

import (
	"math"
	"sort"
	"strings"
	"time"

	"miya/internal/agent/catalog"
)

// Range filters which events are included in summary KPIs and breakdowns.
type Range string

const (
	Range7Days  Range = "7d"
	Range30Days Range = "30d"
	Range90Days Range = "90d"
	RangeAll    Range = "all"
)

// TokenCounts holds normalized token counts for an API turn or aggregate.
// InputTokens is strictly UNCACHED input tokens so that:
//
//	TotalInput = InputTokens + CacheReadTokens + CacheWriteTokens
//	TotalTokens = TotalInput + OutputTokens
type TokenCounts struct {
	InputTokens        int64   `json:"inputTokens"`
	CacheReadTokens    int64   `json:"cacheReadTokens"`
	CacheWriteTokens   int64   `json:"cacheWriteTokens"`
	CacheWrite1hTokens int64   `json:"cacheWrite1hTokens,omitempty"`
	OutputTokens       int64   `json:"outputTokens"`
	ReasoningTokens    int64   `json:"reasoningTokens,omitempty"`
	Requests           int     `json:"requests"`
	CostUSD            float64 `json:"costUsd"`
	CacheSavedUSD      float64 `json:"cacheSavedUsd"`
}

func (c *TokenCounts) Add(other TokenCounts) {
	c.InputTokens += other.InputTokens
	c.CacheReadTokens += other.CacheReadTokens
	c.CacheWriteTokens += other.CacheWriteTokens
	c.CacheWrite1hTokens += other.CacheWrite1hTokens
	c.OutputTokens += other.OutputTokens
	c.ReasoningTokens += other.ReasoningTokens
	c.Requests += other.Requests
	c.CostUSD += other.CostUSD
	c.CacheSavedUSD += other.CacheSavedUSD
}

// TotalInput returns all input tokens (uncached + cache read + cache write).
func (c TokenCounts) TotalInput() int64 {
	return c.InputTokens + c.CacheReadTokens + c.CacheWriteTokens
}

// TotalTokens returns total input + output tokens.
func (c TokenCounts) TotalTokens() int64 {
	return c.TotalInput() + c.OutputTokens
}

// CacheHitRate returns CacheReadTokens / TotalInput in [0, 1].
// Returns 0 when there are no input tokens.
func (c TokenCounts) CacheHitRate() float64 {
	totalIn := c.TotalInput()
	if totalIn <= 0 {
		return 0
	}
	rate := float64(c.CacheReadTokens) / float64(totalIn)
	return math.Max(0, math.Min(1, rate))
}

// Bucket is one pre-aggregated (local calendar day, agent, model) cell.
type Bucket struct {
	Date   string      `json:"date"` // YYYY-MM-DD in local time
	Agent  string      `json:"agent"`
	Model  string      `json:"model"`
	Counts TokenCounts `json:"counts"`
	// Priced indicates whether the model matched a known pricing entry or
	// reported cost from the agent.
	Priced bool `json:"priced"`
}

// Report is the serializable dataset computed once per scan (and sent over
// host RPC for remote workspaces). Client views filter/group it instantaneously
// by Range and Agent without re-scanning disk.
type Report struct {
	GeneratedAt   time.Time `json:"generatedAt"`
	FilesScanned  int       `json:"filesScanned"`
	FilesSkipped  int       `json:"filesSkipped,omitempty"`
	Buckets       []Bucket  `json:"buckets,omitempty"`
	PricingLoaded bool      `json:"pricingLoaded,omitempty"`
}

// DaySummary aggregates usage for a single local calendar day (YYYY-MM-DD).
type DaySummary struct {
	Date   string
	Counts TokenCounts
}

// ModelSummary aggregates usage for one model across the active filter.
type ModelSummary struct {
	Model        string
	PrimaryAgent string
	Agents       []string
	Counts       TokenCounts
	CostShare    float64 // [0, 1]
	TokenShare   float64 // [0, 1]
	Priced       bool
}

// AgentSummary aggregates usage for one agent across the active filter.
type AgentSummary struct {
	Agent      string
	Counts     TokenCounts
	CostShare  float64
	TokenShare float64
}

// Summary is the filtered projection rendered by the Usage settings pane.
type Summary struct {
	Range          Range
	AgentFilter    string
	Total          TokenCounts
	ActiveDays     int
	Models         []ModelSummary
	Agents         []AgentSummary
	AvailableAgent []string
	// HeatmapDays covers all days matching AgentFilter (independent of Range)
	// so the activity heatmap can always display the full trailing calendar
	// while KPIs and tables follow Range.
	HeatmapDays    map[string]DaySummary
	CurrentStreak  int
	LongestStreak  int
	PeakDay        DaySummary
	UnpricedModels int
}

// Filter projects Report into a Summary for the requested time range and
// optional agent filter ("" means all agents). now defines "today" in local time.
func (r Report) Filter(rng Range, agentFilter string, now time.Time) Summary {
	if now.IsZero() {
		now = time.Now()
	}
	localNow := now.In(time.Local)
	today := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, time.Local)
	var cutoff string
	switch rng {
	case Range7Days:
		cutoff = today.AddDate(0, 0, -6).Format("2006-01-02")
	case Range30Days:
		cutoff = today.AddDate(0, 0, -29).Format("2006-01-02")
	case Range90Days:
		cutoff = today.AddDate(0, 0, -89).Format("2006-01-02")
	default:
		rng = RangeAll
	}
	agentFilter = strings.TrimSpace(agentFilter)

	out := Summary{
		Range:       rng,
		AgentFilter: agentFilter,
		HeatmapDays: make(map[string]DaySummary),
	}

	availAgentsSet := make(map[string]bool)
	activeDays := make(map[string]bool)
	modelMap := make(map[string]*ModelSummary)
	modelAgentTokens := make(map[string]map[string]int64)
	agentMap := make(map[string]*AgentSummary)

	for _, b := range r.Buckets {
		if b.Counts.TotalTokens() == 0 && b.Counts.Requests == 0 {
			continue
		}
		if b.Agent != "" {
			availAgentsSet[b.Agent] = true
		}
		if agentFilter != "" && b.Agent != agentFilter {
			continue
		}
		if b.Date != "" {
			day := out.HeatmapDays[b.Date]
			day.Date = b.Date
			day.Counts.Add(b.Counts)
			out.HeatmapDays[b.Date] = day
		}
		if cutoff != "" && b.Date < cutoff {
			continue
		}

		out.Total.Add(b.Counts)
		if b.Date != "" {
			activeDays[b.Date] = true
		}

		mKey := b.Model
		if mKey == "" {
			mKey = "unknown"
		}
		ms := modelMap[mKey]
		if ms == nil {
			ms = &ModelSummary{Model: mKey, Priced: b.Priced}
			modelMap[mKey] = ms
			modelAgentTokens[mKey] = make(map[string]int64)
		}
		ms.Counts.Add(b.Counts)
		if b.Priced {
			ms.Priced = true
		}
		if b.Agent != "" {
			modelAgentTokens[mKey][b.Agent] += b.Counts.TotalTokens()
		}

		if b.Agent != "" {
			as := agentMap[b.Agent]
			if as == nil {
				as = &AgentSummary{Agent: b.Agent}
				agentMap[b.Agent] = as
			}
			as.Counts.Add(b.Counts)
		}
	}

	out.ActiveDays = len(activeDays)

	// Order available agents in catalog order.
	for _, d := range catalog.All() {
		if availAgentsSet[d.ID] {
			out.AvailableAgent = append(out.AvailableAgent, d.ID)
			delete(availAgentsSet, d.ID)
		}
	}
	if len(availAgentsSet) > 0 {
		var extra []string
		for id := range availAgentsSet {
			extra = append(extra, id)
		}
		sort.Strings(extra)
		out.AvailableAgent = append(out.AvailableAgent, extra...)
	}

	totalCost := out.Total.CostUSD
	totalTokens := float64(out.Total.TotalTokens())

	out.Models = make([]ModelSummary, 0, len(modelMap))
	for mKey, ms := range modelMap {
		if totalCost > 0 {
			ms.CostShare = ms.Counts.CostUSD / totalCost
		}
		if totalTokens > 0 {
			ms.TokenShare = float64(ms.Counts.TotalTokens()) / totalTokens
		}
		if !ms.Priced && ms.Counts.CostUSD == 0 {
			out.UnpricedModels++
		}
		var bestAgent string
		var bestTok int64 = -1
		for aid, tok := range modelAgentTokens[mKey] {
			ms.Agents = append(ms.Agents, aid)
			if tok > bestTok || (tok == bestTok && aid < bestAgent) {
				bestTok, bestAgent = tok, aid
			}
		}
		sort.Strings(ms.Agents)
		ms.PrimaryAgent = bestAgent
		out.Models = append(out.Models, *ms)
	}
	sort.Slice(out.Models, func(i, j int) bool {
		if out.Models[i].Counts.CostUSD != out.Models[j].Counts.CostUSD {
			return out.Models[i].Counts.CostUSD > out.Models[j].Counts.CostUSD
		}
		if out.Models[i].Counts.TotalTokens() != out.Models[j].Counts.TotalTokens() {
			return out.Models[i].Counts.TotalTokens() > out.Models[j].Counts.TotalTokens()
		}
		return out.Models[i].Model < out.Models[j].Model
	})

	out.Agents = make([]AgentSummary, 0, len(agentMap))
	for _, as := range agentMap {
		if totalCost > 0 {
			as.CostShare = as.Counts.CostUSD / totalCost
		}
		if totalTokens > 0 {
			as.TokenShare = float64(as.Counts.TotalTokens()) / totalTokens
		}
		out.Agents = append(out.Agents, *as)
	}
	sort.Slice(out.Agents, func(i, j int) bool {
		if out.Agents[i].Counts.CostUSD != out.Agents[j].Counts.CostUSD {
			return out.Agents[i].Counts.CostUSD > out.Agents[j].Counts.CostUSD
		}
		if out.Agents[i].Counts.TotalTokens() != out.Agents[j].Counts.TotalTokens() {
			return out.Agents[i].Counts.TotalTokens() > out.Agents[j].Counts.TotalTokens()
		}
		return out.Agents[i].Agent < out.Agents[j].Agent
	})

	// Compute streaks and peak day across HeatmapDays.
	out.CurrentStreak, out.LongestStreak, out.PeakDay = computeDayStats(out.HeatmapDays, today)
	return out
}

func computeDayStats(days map[string]DaySummary, today time.Time) (currentStreak, longestStreak int, peak DaySummary) {
	if len(days) == 0 {
		return 0, 0, DaySummary{}
	}
	dates := make([]string, 0, len(days))
	for date, d := range days {
		if d.Counts.TotalTokens() == 0 && d.Counts.Requests == 0 {
			continue
		}
		dates = append(dates, date)
		if d.Counts.CostUSD > peak.Counts.CostUSD ||
			(d.Counts.CostUSD == peak.Counts.CostUSD && d.Counts.TotalTokens() > peak.Counts.TotalTokens()) {
			peak = d
		}
	}
	sort.Strings(dates)

	var prev time.Time
	run := 0
	for _, ds := range dates {
		t, err := time.ParseInLocation("2006-01-02", ds, time.Local)
		if err != nil {
			continue
		}
		if !prev.IsZero() && int(math.Round(t.Sub(prev).Hours()/24)) == 1 {
			run++
		} else {
			run = 1
		}
		if run > longestStreak {
			longestStreak = run
		}
		prev = t
	}

	// Current streak counts back from today (or yesterday if today has no activity yet).
	cursor := today
	if _, ok := days[cursor.Format("2006-01-02")]; !ok {
		cursor = cursor.AddDate(0, 0, -1)
	}
	for {
		d, ok := days[cursor.Format("2006-01-02")]
		if !ok || (d.Counts.TotalTokens() == 0 && d.Counts.Requests == 0) {
			break
		}
		currentStreak++
		cursor = cursor.AddDate(0, 0, -1)
	}
	return currentStreak, longestStreak, peak
}
