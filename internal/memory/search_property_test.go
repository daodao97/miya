package memory

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// naiveTermsReference is the simple, unoptimized reference tokenizer.
func naiveTermsReference(s string) map[string]bool {
	s = strings.ToLower(norm.NFKC.String(s))
	seen := map[string]bool{}
	add := func(v string) {
		if v != "" {
			seen[v] = true
		}
	}
	var word, han []rune
	flushWord := func() { add(string(word)); word = nil }
	flushHan := func() {
		if len(han) == 1 {
			add(string(han))
		}
		for i := 1; i < len(han); i++ {
			add(string(han[i-1 : i+1]))
		}
		han = nil
	}
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			han = append(han, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			flushHan()
			word = append(word, r)
		default:
			flushWord()
			flushHan()
		}
	}
	flushWord()
	flushHan()
	return seen
}

// naiveSearchReference computes Search results via brute-force O(N*Q) scan
// with zero indexing or bloom filtering.
func naiveSearchReference(docs []document, queries []string, task string, limit int, now time.Time) []Entry {
	type sq struct {
		tokens []string
		phrase string
	}
	var qs []sq
	seenPhrase := map[string]bool{}
	for _, q := range queries {
		normQ := strings.ToLower(norm.NFKC.String(q))
		tokSet := naiveTermsReference(q)
		phrase := strings.TrimSpace(normQ)
		if len(tokSet) == 0 || seenPhrase[phrase] {
			continue
		}
		seenPhrase[phrase] = true
		toks := make([]string, 0, len(tokSet))
		for k := range tokSet {
			toks = append(toks, k)
		}
		qs = append(qs, sq{tokens: toks, phrase: phrase})
	}
	if len(qs) == 0 && strings.TrimSpace(task) == "" {
		return []Entry{}
	}
	type hit struct {
		e     Entry
		score int
	}
	var hits []hit
	for _, doc := range docs {
		for _, e := range latest(doc) {
			e = effective(e, now)
			if e.State != EntryActive || doc.Scope.Kind == "user" && e.Kind != "preference" {
				continue
			}
			if e.Kind == "progress" && (task == "" || e.TaskKey != task) {
				continue
			}
			content := strings.ToLower(norm.NFKC.String(e.Content))
			words := naiveTermsReference(e.Content)
			score := 0
			for _, q := range qs {
				matched := 0
				for _, w := range q.tokens {
					if words[w] {
						matched += 2
					}
				}
				if strings.Contains(content, q.phrase) {
					matched += 5
				}
				if matched > score {
					score = matched
				}
			}
			if task != "" && e.TaskKey == task {
				score += 8
			}
			if score > 0 {
				hits = append(hits, hit{e, score})
			}
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		if !hits[i].e.ObservedAt.Equal(hits[j].e.ObservedAt) {
			return hits[i].e.ObservedAt.After(hits[j].e.ObservedAt)
		}
		return hits[i].e.ID < hits[j].e.ID
	})
	if limit <= 0 || limit > 5 {
		limit = 5
	}
	out := []Entry{}
	budget := 4000
	for _, h := range hits {
		h.e.Sources = append([]Source(nil), h.e.Sources...)
		for i := range h.e.Sources {
			h.e.Sources[i].Quote = ""
		}
		cost := utf8.RuneCountInString(h.e.Content) + len(h.e.ID) + 80
		for _, src := range h.e.Sources {
			cost += utf8.RuneCountInString(src.Thread) + 80
		}
		if cost > budget {
			continue
		}
		budget -= cost
		out = append(out, h.e)
		if len(out) == limit {
			break
		}
	}
	return out
}

// TestSearchIndexedEquivalenceProperty verifies that the inverted-index +
// bigram-bloom Search produces bit-for-bit identical results to brute-force
// scanning across randomized ASCII, NFKC fullwidth, CJK, multi-version,
// expired, progress, and user-preference datasets.
func TestSearchIndexedEquivalenceProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))
	vocab := []string{
		"pgxpool", "billing", "PostgreSQL", "REDIS_URL", "Go1.27", "API",
		"数据库", "连接池", "缓存", "账单服务", "中", "ＡＰＩ", "foo_bar",
		"alpha", "beta", "gamma", "x", "y", "z", "deploy", "kubernetes",
	}
	tasks := []string{"", "task-a", "task-b"}

	for trial := 0; trial < 20; trial++ {
		scope, err := ProjectScope(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		store := New(filepath.Join(t.TempDir(), "mem"))
		base := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
		store.now = func() time.Time { return base }

		nEntries := 5 + rng.Intn(40)
		projDoc := document{
			Format:   FormatVersion,
			Scope:    scope,
			Settings: Settings{UseUserPreferences: rng.Intn(2) == 0},
		}
		for i := 0; i < nEntries; i++ {
			id := fmt.Sprintf("e-%02d", i)
			versions := 1 + rng.Intn(2)
			for v := 1; v <= versions; v++ {
				wCount := 1 + rng.Intn(6)
				parts := make([]string, wCount)
				for j := range parts {
					parts[j] = vocab[rng.Intn(len(vocab))]
				}
				state := EntryActive
				if v < versions {
					state = EntrySuperseded
				} else if rng.Intn(8) == 0 {
					state = EntrySuperseded
				}
				kind := "fact"
				taskKey := ""
				if rng.Intn(5) == 0 {
					kind = "progress"
					taskKey = tasks[1+rng.Intn(len(tasks)-1)]
				}
				var validUntil time.Time
				if rng.Intn(6) == 0 {
					validUntil = base.Add(time.Duration(rng.Intn(3)-1) * time.Hour)
				}
				projDoc.Entries = append(projDoc.Entries, Entry{
					ID:         id,
					Version:    uint64(v),
					Scope:      scope,
					Kind:       kind,
					State:      state,
					TaskKey:    taskKey,
					Content:    strings.Join(parts, " "),
					ObservedAt: base.Add(time.Duration(rng.Intn(100)) * time.Second),
					ValidUntil: validUntil,
					Sources:    []Source{{EvidenceKind: "manual", Thread: "th-1", Quote: "secret quote", ObservedAt: base}},
				})
			}
		}
		if err := store.commit(projDoc); err != nil {
			t.Fatalf("commit proj: %v", err)
		}

		userDoc := document{Format: FormatVersion, Scope: UserScope()}
		for i := 0; i < 6; i++ {
			parts := []string{vocab[rng.Intn(len(vocab))], vocab[rng.Intn(len(vocab))]}
			userDoc.Entries = append(userDoc.Entries, Entry{
				ID:         fmt.Sprintf("u-%02d", i),
				Version:    1,
				Scope:      UserScope(),
				Kind:       "preference",
				State:      EntryActive,
				Content:    strings.Join(parts, " "),
				ObservedAt: base.Add(time.Duration(i) * time.Second),
				Sources:    []Source{{EvidenceKind: "manual", Thread: "u-1", Quote: "q", ObservedAt: base}},
			})
		}
		if err := store.commit(userDoc); err != nil {
			t.Fatalf("commit user: %v", err)
		}

		docs := []document{projDoc}
		if projDoc.Settings.UseUserPreferences {
			docs = append(docs, userDoc)
		}

		for q := 0; q < 25; q++ {
			query := vocab[rng.Intn(len(vocab))]
			if rng.Intn(2) == 0 {
				query += " " + vocab[rng.Intn(len(vocab))]
			}
			var alts []string
			for a := 0; a < rng.Intn(3); a++ {
				alts = append(alts, vocab[rng.Intn(len(vocab))])
			}
			task := tasks[rng.Intn(len(tasks))]
			limit := rng.Intn(7)

			got, err := store.Search(scope, query, task, limit, alts...)
			if err != nil {
				t.Fatalf("Search error: %v", err)
			}
			want := naiveSearchReference(docs, append([]string{query}, alts...), task, limit, base)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("trial=%d q=%d mismatch for query=%q alts=%v task=%q limit=%d\ngot:  %#v\nwant: %#v",
					trial, q, query, alts, task, limit, got, want)
			}
			// Invariant: Search must strip source quotes and never exceed limit.
			maxLim := limit
			if maxLim <= 0 || maxLim > 5 {
				maxLim = 5
			}
			if len(got) > maxLim {
				t.Fatalf("len(got)=%d exceeds limit=%d", len(got), maxLim)
			}
			for _, e := range got {
				for _, src := range e.Sources {
					if src.Quote != "" {
						t.Fatalf("quote leaked in Search result %s", e.ID)
					}
				}
			}
		}
	}
}
