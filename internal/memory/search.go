package memory

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// normalized returns NFKC-normalized lowercase text.
// For pure ASCII strings NFKC is the identity function, so we skip norm.NFKC.
func normalized(s string) string {
	if isASCII(s) {
		return strings.ToLower(s)
	}
	return strings.ToLower(norm.NFKC.String(s))
}

type bloom128 [2]uint64

func bigramBloom(s string) bloom128 {
	var b bloom128
	for i := 0; i+1 < len(s); i++ {
		h := (uint32(s[i])*131 + uint32(s[i+1])) & 127
		b[h>>6] |= 1 << (h & 63)
	}
	return b
}

func (b bloom128) containsAll(mask bloom128) bool {
	return b[0]&mask[0] == mask[0] && b[1]&mask[1] == mask[1]
}

type indexedEntry struct {
	entry      Entry
	normalized string
	words      map[string]struct{}
}

type scopeSearchIndex struct {
	revision   uint64
	entryCount int
	entries    []indexedEntry
	blooms     []bloom128
	postings   map[string][]int
	byTask     map[string][]int
}

func (s *Store) scopeIndex(doc document) *scopeSearchIndex {
	if s.searchIndex != nil {
		if idx, ok := s.searchIndex[doc.Scope]; ok && idx.revision == doc.Revision && idx.entryCount == len(doc.Entries) {
			return idx
		}
	}
	lat := latest(doc)
	idx := &scopeSearchIndex{
		revision:   doc.Revision,
		entryCount: len(doc.Entries),
		entries:    make([]indexedEntry, 0, len(lat)),
		blooms:     make([]bloom128, 0, len(lat)),
		postings:   make(map[string][]int, len(lat)*4),
		byTask:     make(map[string][]int),
	}
	for _, e := range lat {
		if e.State != EntryActive || doc.Scope.Kind == "user" && e.Kind != "preference" {
			continue
		}
		normText := normalized(e.Content)
		toks := termsNormalized(normText)
		wordSet := make(map[string]struct{}, len(toks))
		pos := len(idx.entries)
		for _, w := range toks {
			wordSet[w] = struct{}{}
			idx.postings[w] = append(idx.postings[w], pos)
		}
		if e.TaskKey != "" {
			idx.byTask[e.TaskKey] = append(idx.byTask[e.TaskKey], pos)
		}
		idx.entries = append(idx.entries, indexedEntry{
			entry:      e,
			normalized: normText,
			words:      wordSet,
		})
		idx.blooms = append(idx.blooms, bigramBloom(normText))
	}
	if s.searchIndex == nil {
		s.searchIndex = make(map[Scope]*scopeSearchIndex, 4)
	}
	s.searchIndex[doc.Scope] = idx
	return idx
}

func termsNormalized(s string) []string {
	var out []string
	var seen map[string]struct{}
	add := func(v string) {
		if v == "" {
			return
		}
		if len(out) < 8 {
			for _, existing := range out {
				if existing == v {
					return
				}
			}
			out = append(out, v)
			return
		}
		if seen == nil {
			seen = make(map[string]struct{}, 16)
			for _, existing := range out {
				seen[existing] = struct{}{}
			}
		}
		if _, dup := seen[v]; !dup {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	// Fast path for pure ASCII: slice directly into s with zero rune allocation.
	if isASCII(s) {
		start := -1
		for i := 0; i < len(s); i++ {
			c := s[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || (c >= 'A' && c <= 'Z') {
				if start < 0 {
					start = i
				}
			} else if start >= 0 {
				add(s[start:i])
				start = -1
			}
		}
		if start >= 0 {
			add(s[start:])
		}
		return out
	}

	var word, han []rune
	flushWord := func() {
		if len(word) > 0 {
			add(string(word))
			word = word[:0]
		}
	}
	flushHan := func() {
		if len(han) == 1 {
			add(string(han))
		}
		for i := 1; i < len(han); i++ {
			add(string(han[i-1 : i+1]))
		}
		han = han[:0]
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
	return out
}

// MaxAlternates bounds the alternate wordings (synonyms, translations,
// identifiers) one search accepts besides its query.
const MaxAlternates = 6

// Search is keyword retrieval, scoped before ranking. It never calls a model.
// Empty or unrelated queries return no entries. Management uses List instead.
// Each alternate wording is scored on its own and an entry keeps its best
// score, so several synonyms matching one broad entry do not outrank a
// precise match.
func (s *Store) Search(project Scope, query, task string, limit int, alternates ...string) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(alternates) > MaxAlternates {
		alternates = alternates[:MaxAlternates]
	}
	return s.search(project, append([]string{query}, alternates...), task, limit)
}

type searchQuery struct {
	tokens    []string
	phrase    string
	bloom     bloom128
	useBloom  bool
}

func searchQueries(queries []string) []searchQuery {
	out := make([]searchQuery, 0, len(queries))
	for _, q := range queries {
		normText := normalized(q)
		tokens := termsNormalized(normText)
		phrase := strings.TrimSpace(normText)
		if len(tokens) == 0 {
			continue
		}
		dup := false
		for _, prev := range out {
			if prev.phrase == phrase {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		sq := searchQuery{tokens: tokens, phrase: phrase}
		if len(phrase) >= 2 {
			sq.bloom = bigramBloom(phrase)
			sq.useBloom = true
		}
		out = append(out, sq)
	}
	return out
}

func (s *Store) search(project Scope, queries []string, task string, limit int) ([]Entry, error) {
	d, err := s.read(project)
	if err != nil {
		return nil, err
	}
	if d.Settings.Disabled {
		return []Entry{}, nil
	}
	var docsBuf [2]document
	docs := docsBuf[:1]
	docs[0] = d
	if d.Settings.UseUserPreferences && project.Kind != "user" {
		user, err := s.read(UserScope())
		if err != nil {
			return nil, err
		}
		docs = append(docs, user)
	}
	qs := searchQueries(queries)
	if len(qs) == 0 && strings.TrimSpace(task) == "" {
		return []Entry{}, nil
	}
	type hit struct {
		e     Entry
		score int
	}
	var hits []hit
	now := s.now()

	for _, doc := range docs {
		idx := s.scopeIndex(doc)
		n := len(idx.entries)
		if n == 0 {
			continue
		}

		// Collect candidate entry indices via inverted index + sound bloom prefilter.
		// If any query has a 1-byte phrase (useBloom == false), fall back to full scan.
		fullScan := false
		for _, q := range qs {
			if !q.useBloom {
				fullScan = true
				break
			}
		}

		scoreEntry := func(i int) {
			ie := &idx.entries[i]
			e := ie.entry
			if !e.ValidUntil.IsZero() {
				e = effective(e, now)
				if e.State != EntryActive {
					return
				}
			}
			if e.Kind == "progress" && (task == "" || e.TaskKey != task) {
				return
			}
			score := 0
			for _, q := range qs {
				matched := 0
				for _, w := range q.tokens {
					if _, ok := ie.words[w]; ok {
						matched += 2
					}
				}
				if (!q.useBloom || idx.blooms[i].containsAll(q.bloom)) && strings.Contains(ie.normalized, q.phrase) {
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

		if fullScan {
			for i := 0; i < n; i++ {
				scoreEntry(i)
			}
			continue
		}

		// Compact bitset for candidate deduplication (zero-alloc for <= 4096 entries).
		var stackBits [64]uint64
		var seen []uint64
		wordsNeeded := (n + 63) / 64
		if wordsNeeded <= len(stackBits) {
			seen = stackBits[:wordsNeeded]
		} else {
			seen = make([]uint64, wordsNeeded)
		}
		var candBuf [32]int
		cands := candBuf[:0]
		addCand := func(i int) {
			w := i >> 6
			bit := uint64(1) << (uint(i) & 63)
			if seen[w]&bit == 0 {
				seen[w] |= bit
				cands = append(cands, i)
			}
		}

		for _, q := range qs {
			for _, w := range q.tokens {
				for _, pos := range idx.postings[w] {
					addCand(pos)
				}
			}
			qb0, qb1 := q.bloom[0], q.bloom[1]
			for i, b := range idx.blooms {
				if b[0]&qb0 == qb0 && b[1]&qb1 == qb1 {
					addCand(i)
				}
			}
		}
		if task != "" {
			for _, pos := range idx.byTask[task] {
				addCand(pos)
			}
		}
		// Preserve original entry order for stable tie-breaking.
		if len(cands) > 1 {
			sort.Ints(cands)
		}
		for _, i := range cands {
			scoreEntry(i)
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
	out := make([]Entry, 0, min(limit, len(hits)))
	budget := 4000
	for _, h := range hits {
		h.e.Sources = append([]Source(nil), h.e.Sources...)
		// Retrieval sends compact source locators; full evidence excerpts remain
		// available in management. Repeated corrections must not consume the
		// entire recall budget with their historical quotes.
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
	return out, nil
}
