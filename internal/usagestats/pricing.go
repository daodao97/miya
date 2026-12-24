package usagestats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// PriceTier defines higher per-1M-token rates when a single request's total
// input tokens exceed InputTokensAbove (e.g. >200k or >272k long-context tier).
type PriceTier struct {
	InputTokensAbove int64   `json:"inputTokensAbove"`
	Input            float64 `json:"input"`
	Output           float64 `json:"output"`
	CacheRead        float64 `json:"cacheRead"`
	CacheWrite       float64 `json:"cacheWrite"`
}

// ModelPrice holds USD per 1,000,000 tokens for a model.
type ModelPrice struct {
	Input        float64     `json:"input"`
	Output       float64     `json:"output"`
	CacheRead    float64     `json:"cacheRead"`
	CacheWrite   float64     `json:"cacheWrite"`   // 5-minute / standard cache write
	CacheWrite1h float64     `json:"cacheWrite1h"` // optional 1-hour cache write (defaults to 2x Input if 0)
	Tiers        []PriceTier `json:"tiers,omitempty"`
}

// PriceBook resolves model IDs to per-1M-token USD pricing.
type PriceBook struct {
	exact map[string]ModelPrice
}

// DefaultPriceBook builds the built-in pricing table and merges any local
// models-store.json entries found under the provided pi directories.
func DefaultPriceBook(piDirs ...string) *PriceBook {
	pb := &PriceBook{exact: make(map[string]ModelPrice, len(builtinPrices)+64)}
	for k, v := range builtinPrices {
		pb.exact[normalizeModelKey(k)] = v
	}
	for _, dir := range piDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		pb.loadPiModelsStore(filepath.Join(dir, "models-store.json"))
	}
	return pb
}

func (pb *PriceBook) loadPiModelsStore(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var root map[string]struct {
		Models []struct {
			ID   string `json:"id"`
			Cost struct {
				Input      float64     `json:"input"`
				Output     float64     `json:"output"`
				CacheRead  float64     `json:"cacheRead"`
				CacheWrite float64     `json:"cacheWrite"`
				Tiers      []PriceTier `json:"tiers"`
			} `json:"cost"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &root) != nil {
		return
	}
	for _, prov := range root {
		for _, m := range prov.Models {
			id := normalizeModelKey(m.ID)
			if id == "" || (m.Cost.Input <= 0 && m.Cost.Output <= 0) {
				continue
			}
			// Guard against malformed entries where output is 0 on a paid model
			// when an earlier entry already provided both input and output rates.
			if prev, exists := pb.exact[id]; exists && prev.Output > 0 && m.Cost.Output <= 0 {
				continue
			}
			pb.exact[id] = ModelPrice{
				Input:      m.Cost.Input,
				Output:     m.Cost.Output,
				CacheRead:  m.Cost.CacheRead,
				CacheWrite: m.Cost.CacheWrite,
				Tiers:      m.Cost.Tiers,
			}
		}
	}
}

// Lookup finds pricing for a model name using exact match, normalized match
// (stripping provider prefixes, date suffixes, effort suffixes), and family
// prefix fallback.
func (pb *PriceBook) Lookup(model string) (ModelPrice, bool) {
	if pb == nil {
		return ModelPrice{}, false
	}
	key := normalizeModelKey(model)
	if key == "" {
		return ModelPrice{}, false
	}
	if p, ok := pb.exact[key]; ok {
		return p, true
	}
	// Strip provider prefix like "anthropic/claude-..." or "openai/gpt-...".
	if idx := strings.LastIndexByte(key, '/'); idx >= 0 && idx+1 < len(key) {
		key = key[idx+1:]
		if p, ok := pb.exact[key]; ok {
			return p, true
		}
	}
	// Strip common effort/variant suffixes (e.g. "-high", "-medium", "-low", "-xhigh", "-thinking", ":thinking").
	stripped := stripEffortSuffix(key)
	if stripped != key {
		if p, ok := pb.exact[stripped]; ok {
			return p, true
		}
	}
	// Strip YYYYMMDD or YYYY-MM-DD date suffix.
	noDate := stripDateSuffix(stripped)
	if noDate != stripped {
		if p, ok := pb.exact[noDate]; ok {
			return p, true
		}
	}
	// Longest prefix match among known exact models.
	bestLen := 0
	var best ModelPrice
	for k, v := range pb.exact {
		if len(k) > bestLen && strings.HasPrefix(noDate, k+"-") {
			bestLen, best = len(k), v
		}
	}
	if bestLen > 0 {
		return best, true
	}
	// Family heuristics for unseen point releases.
	return fallbackFamilyPrice(noDate)
}

// EstimateCost computes (costUSD, cacheSavedUSD, priced) for one API turn.
// cacheSavedUSD is the dollar amount saved by reading CacheReadTokens at the
// cache-read discount instead of full uncached input price.
func (pb *PriceBook) EstimateCost(model string, c TokenCounts) (costUSD, cacheSavedUSD float64, priced bool) {
	p, ok := pb.Lookup(model)
	if !ok {
		return 0, 0, false
	}
	inRate, outRate, crRate, cwRate := p.Input, p.Output, p.CacheRead, p.CacheWrite
	totalIn := c.TotalInput()
	for _, tier := range p.Tiers {
		if tier.InputTokensAbove > 0 && totalIn > tier.InputTokensAbove {
			if tier.Input > 0 {
				inRate = tier.Input
			}
			if tier.Output > 0 {
				outRate = tier.Output
			}
			if tier.CacheRead >= 0 {
				crRate = tier.CacheRead
			}
			if tier.CacheWrite >= 0 {
				cwRate = tier.CacheWrite
			}
		}
	}
	if cwRate == 0 && c.CacheWriteTokens > 0 && inRate > 0 {
		cwRate = inRate * 1.25
	}
	cw1hRate := p.CacheWrite1h
	if cw1hRate == 0 && inRate > 0 {
		cw1hRate = inRate * 2.0
	}
	cw5m := c.CacheWriteTokens - c.CacheWrite1hTokens
	if cw5m < 0 {
		cw5m = 0
	}
	const perM = 1_000_000.0
	costUSD = (float64(c.InputTokens)*inRate +
		float64(c.CacheReadTokens)*crRate +
		float64(cw5m)*cwRate +
		float64(c.CacheWrite1hTokens)*cw1hRate +
		float64(c.OutputTokens)*outRate) / perM
	if c.CacheReadTokens > 0 && inRate > crRate {
		cacheSavedUSD = float64(c.CacheReadTokens) * (inRate - crRate) / perM
	}
	return costUSD, cacheSavedUSD, true
}

func normalizeModelKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	return s
}

func stripEffortSuffix(s string) string {
	if idx := strings.IndexByte(s, ':'); idx > 0 {
		s = s[:idx]
	}
	for _, suf := range []string{"-xhigh", "-high", "-medium", "-low", "-minimal", "-thinking", "-max", "-fast", "-1m"} {
		if strings.HasSuffix(s, suf) && len(s) > len(suf) {
			s = strings.TrimSuffix(s, suf)
		}
	}
	return s
}

func stripDateSuffix(s string) string {
	// Match trailing -YYYYMMDD (9 chars).
	if len(s) > 9 && s[len(s)-9] == '-' && isDigits(s[len(s)-8:]) {
		return s[:len(s)-9]
	}
	// Match trailing -YYYY-MM-DD (11 chars).
	if len(s) > 11 && s[len(s)-11] == '-' && s[len(s)-6] == '-' && s[len(s)-3] == '-' &&
		isDigits(s[len(s)-10:len(s)-6]) && isDigits(s[len(s)-5:len(s)-3]) && isDigits(s[len(s)-2:]) {
		return s[:len(s)-11]
	}
	return s
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func fallbackFamilyPrice(model string) (ModelPrice, bool) {
	switch {
	case strings.Contains(model, "claude-opus"):
		return builtinPrices["claude-opus-4-6"], true
	case strings.Contains(model, "claude-sonnet"):
		return builtinPrices["claude-sonnet-4-6"], true
	case strings.Contains(model, "claude-haiku"):
		return builtinPrices["claude-haiku-4-5"], true
	case strings.Contains(model, "gpt-6") && strings.Contains(model, "astra"):
		return builtinPrices["gpt-6.3-astra"], true
	case strings.Contains(model, "gpt-6") && strings.Contains(model, "sol"):
		return builtinPrices["gpt-6.2-sol"], true
	case strings.Contains(model, "gpt-6") && strings.Contains(model, "luna"):
		return builtinPrices["gpt-6-luna"], true
	case strings.Contains(model, "gpt-5") && strings.Contains(model, "mini"):
		return builtinPrices["gpt-5.4-mini"], true
	case strings.Contains(model, "gpt-5") && strings.Contains(model, "nano"):
		return builtinPrices["gpt-5.4-nano"], true
	case strings.Contains(model, "gpt-5"):
		return builtinPrices["gpt-5.4"], true
	case strings.Contains(model, "gemini-4-neon"):
		return builtinPrices["gemini-4-neon"], true
	case strings.Contains(model, "gemini-4-carbon"):
		return builtinPrices["gemini-4-carbon"], true
	case strings.Contains(model, "gemini-4-hydrogen"):
		return builtinPrices["gemini-4-hydrogen"], true
	case strings.Contains(model, "gemini-4-argon"):
		return builtinPrices["gemini-4-argon"], true
	case strings.Contains(model, "gemini") && strings.Contains(model, "flash-lite"):
		return builtinPrices["gemini-2.5-flash-lite"], true
	case strings.Contains(model, "gemini") && strings.Contains(model, "flash"):
		return builtinPrices["gemini-2.5-flash"], true
	case strings.Contains(model, "gemini") && strings.Contains(model, "pro"):
		return builtinPrices["gemini-2.5-pro"], true
	case strings.Contains(model, "deepseek") && strings.Contains(model, "flash"):
		return builtinPrices["deepseek-flash"], true
	case strings.Contains(model, "deepseek"):
		return builtinPrices["deepseek-v4-pro"], true
	}
	return ModelPrice{}, false
}

// builtinPrices holds USD per 1M tokens for common models across Anthropic,
// OpenAI, Google, and DeepSeek.
var builtinPrices = map[string]ModelPrice{
	// Anthropic Claude
	"claude-opus-5-5":   {Input: 4.0, Output: 20.0, CacheRead: 0.2, CacheWrite: 5.0},
	"claude-sonnet-5-5": {Input: 2.0, Output: 10.0, CacheRead: 0.1, CacheWrite: 2.5},
	"claude-haiku-5-5": {
		Input: 0.1, Output: 0.5, CacheRead: 0.01, CacheWrite: 0.125,
		Tiers: []PriceTier{{InputTokensAbove: 100000, Input: 0.5, Output: 2.5, CacheRead: 0.05, CacheWrite: 0.625}},
	},
	"claude-opus-5":     {Input: 5.0, Output: 25.0, CacheRead: 0.5, CacheWrite: 6.25},
	"claude-sonnet-5":   {Input: 2.0, Output: 10.0, CacheRead: 0.2, CacheWrite: 2.5},
	"claude-opus-4-6":   {Input: 5.0, Output: 25.0, CacheRead: 0.5, CacheWrite: 6.25},
	"claude-opus-4-5":   {Input: 5.0, Output: 25.0, CacheRead: 0.5, CacheWrite: 6.25},
	"claude-opus-4-1":   {Input: 15.0, Output: 75.0, CacheRead: 1.5, CacheWrite: 18.75},
	"claude-opus-4":     {Input: 15.0, Output: 75.0, CacheRead: 1.5, CacheWrite: 18.75},
	"claude-sonnet-4-6": {Input: 3.0, Output: 15.0, CacheRead: 0.3, CacheWrite: 3.75},
	"claude-sonnet-4-5": {Input: 3.0, Output: 15.0, CacheRead: 0.3, CacheWrite: 3.75},
	"claude-sonnet-4":   {Input: 3.0, Output: 15.0, CacheRead: 0.3, CacheWrite: 3.75},
	"claude-3-7-sonnet": {Input: 3.0, Output: 15.0, CacheRead: 0.3, CacheWrite: 3.75},
	"claude-3-5-sonnet": {Input: 3.0, Output: 15.0, CacheRead: 0.3, CacheWrite: 3.75},
	"claude-haiku-4-5":  {Input: 1.0, Output: 5.0, CacheRead: 0.1, CacheWrite: 1.25},
	"claude-3-5-haiku":  {Input: 0.8, Output: 4.0, CacheRead: 0.08, CacheWrite: 1.0},

	// OpenAI GPT / Codex / o-series
	"gpt-6.3-astra": {
		Input: 8.0, Output: 40.0, CacheRead: 0.4, CacheWrite: 10.0,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 16.0, Output: 60.0, CacheRead: 0.8, CacheWrite: 20.0}},
	},
	"gpt-6.2-astra": {
		Input: 8.0, Output: 40.0, CacheRead: 0.4, CacheWrite: 10.0,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 16.0, Output: 60.0, CacheRead: 0.8, CacheWrite: 20.0}},
	},
	"gpt-6.2-sol": {
		Input: 2.0, Output: 10.0, CacheRead: 0.1, CacheWrite: 2.5,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 4.0, Output: 15.0, CacheRead: 0.2, CacheWrite: 5.0}},
	},
	"gpt-6.1-sol": {
		Input: 2.0, Output: 10.0, CacheRead: 0.1, CacheWrite: 2.5,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 4.0, Output: 15.0, CacheRead: 0.2, CacheWrite: 5.0}},
	},
	"gpt-6.1-terra": {
		Input: 1.0, Output: 5.0, CacheRead: 0.05, CacheWrite: 1.25,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 2.0, Output: 7.5, CacheRead: 0.1, CacheWrite: 2.5}},
	},
	"gpt-6-astra": {
		Input: 10.0, Output: 50.0, CacheRead: 1.0, CacheWrite: 12.5,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 20.0, Output: 75.0, CacheRead: 2.0, CacheWrite: 25.0}},
	},
	"gpt-6-sol": {
		Input: 2.0, Output: 10.0, CacheRead: 0.2, CacheWrite: 2.5,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 4.0, Output: 15.0, CacheRead: 0.4, CacheWrite: 5.0}},
	},
	"gpt-6-luna": {
		Input: 0.1, Output: 0.5, CacheRead: 0.01, CacheWrite: 0.125,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 0.2, Output: 0.75, CacheRead: 0.02, CacheWrite: 0.25}},
	},
	"gpt-5.5": {
		Input: 5.0, Output: 30.0, CacheRead: 0.5,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 10.0, Output: 45.0, CacheRead: 1.0}},
	},
	"gpt-5.4": {
		Input: 2.5, Output: 15.0, CacheRead: 0.25,
		Tiers: []PriceTier{{InputTokensAbove: 272000, Input: 5.0, Output: 22.5, CacheRead: 0.5}},
	},
	"gpt-5.4-mini":  {Input: 0.75, Output: 4.5, CacheRead: 0.075},
	"gpt-5.4-nano":  {Input: 0.2, Output: 1.25, CacheRead: 0.02},
	"gpt-5.3-codex": {Input: 1.75, Output: 14.0, CacheRead: 0.175},
	"gpt-5.2-codex": {Input: 1.75, Output: 14.0, CacheRead: 0.175},
	"gpt-5.2":       {Input: 1.75, Output: 14.0, CacheRead: 0.175},
	"gpt-5.1-codex": {Input: 1.25, Output: 10.0, CacheRead: 0.125},
	"gpt-5.1":       {Input: 1.25, Output: 10.0, CacheRead: 0.125},
	"gpt-5":         {Input: 1.25, Output: 10.0, CacheRead: 0.125},
	"gpt-5-mini":    {Input: 0.25, Output: 2.0, CacheRead: 0.025},
	"gpt-5-nano":    {Input: 0.05, Output: 0.4, CacheRead: 0.005},
	"gpt-4.1":       {Input: 2.0, Output: 8.0, CacheRead: 0.5},
	"gpt-4.1-mini":  {Input: 0.4, Output: 1.6, CacheRead: 0.1},
	"gpt-4.1-nano":  {Input: 0.1, Output: 0.4, CacheRead: 0.025},
	"gpt-4o":        {Input: 2.5, Output: 10.0, CacheRead: 1.25},
	"gpt-4o-mini":   {Input: 0.15, Output: 0.6, CacheRead: 0.075},
	"o3":            {Input: 2.0, Output: 8.0, CacheRead: 0.5},
	"o3-mini":       {Input: 1.1, Output: 4.4, CacheRead: 0.55},
	"o4-mini":       {Input: 1.1, Output: 4.4, CacheRead: 0.275},

	// Google Gemini
	"gemini-4-neon":     {Input: 3.0, Output: 15.0, CacheRead: 0.15},
	"gemini-4-carbon":   {Input: 2.0, Output: 10.0, CacheRead: 0.1},
	"gemini-4-argon":    {Input: 2.0, Output: 10.0, CacheRead: 0.1},
	"gemini-4-hydrogen": {Input: 1.5, Output: 7.5, CacheRead: 0.075},
	"gemini-4-helium":   {Input: 1.0, Output: 5.0, CacheRead: 0.05},
	"gemini-3.1-pro-preview": {
		Input: 2.0, Output: 12.0, CacheRead: 0.2,
		Tiers: []PriceTier{{InputTokensAbove: 200000, Input: 4.0, Output: 18.0, CacheRead: 0.4}},
	},
	"gemini-3-flash-preview": {Input: 0.5, Output: 3.0, CacheRead: 0.05},
	"gemini-2.5-pro": {
		Input: 1.25, Output: 10.0, CacheRead: 0.125,
		Tiers: []PriceTier{{InputTokensAbove: 200000, Input: 2.5, Output: 15.0, CacheRead: 0.25}},
	},
	"gemini-2.5-flash":      {Input: 0.3, Output: 2.5, CacheRead: 0.03},
	"gemini-2.5-flash-lite": {Input: 0.1, Output: 0.4, CacheRead: 0.01},

	// DeepSeek
	"deepseek-v4-pro":   {Input: 0.55, Output: 2.19, CacheRead: 0.07},
	"deepseek-flash":    {Input: 0.27, Output: 1.1, CacheRead: 0.07},
	"deepseek-reasoner": {Input: 0.55, Output: 2.19, CacheRead: 0.14},
	"deepseek-chat":     {Input: 0.27, Output: 1.1, CacheRead: 0.07},
}
