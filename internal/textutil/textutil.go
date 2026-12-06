// Package textutil holds small string helpers shared across Miya.
package textutil

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// FirstNonEmpty returns the first value that is not blank.
func FirstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ClipRunes shortens s to n runes, marking the cut with an ellipsis, and
// guarantees valid UTF-8 output.
func ClipRunes(s string, n int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\ufffd")
	}
	if n <= 0 {
		if s == "" {
			return ""
		}
		return "…"
	}
	if len(s) <= n {
		return s
	}
	count := 0
	for i := range s {
		if count == n {
			return strings.TrimSpace(s[:i]) + "…"
		}
		count++
	}
	return s
}

// Compact trims leading/trailing whitespace and collapses internal whitespace runs
// into single ASCII spaces, equivalent to strings.Join(strings.Fields(s), " ").
func Compact(s string) string {
	// Fast path: check if already compact so common strings allocate nothing.
	clean := true
	prevSpace := true
	for i := 0; i < len(s); {
		var r rune
		var size int
		if s[i] < utf8.RuneSelf {
			r, size = rune(s[i]), 1
		} else {
			r, size = utf8.DecodeRuneInString(s[i:])
		}
		if unicode.IsSpace(r) {
			if prevSpace || r != ' ' || i+size == len(s) {
				clean = false
				break
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
		i += size
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	started := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if started {
				inSpace = true
			}
			continue
		}
		if inSpace {
			b.WriteByte(' ')
			inSpace = false
		}
		b.WriteRune(r)
		started = true
	}
	return b.String()
}

// CompactClip collapses whitespace in s and clips it to at most n runes,
// stopping early on long strings so work is proportional to n.
func CompactClip(s string, n int) string {
	if n <= 0 {
		if strings.TrimSpace(s) == "" {
			return ""
		}
		return "…"
	}
	var b strings.Builder
	b.Grow(min(len(s), n*4))
	runes := 0
	inSpace := false
	started := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if started {
				inSpace = true
			}
			continue
		}
		if runes == n {
			return strings.TrimSpace(b.String()) + "…"
		}
		if inSpace {
			b.WriteByte(' ')
			runes++
			inSpace = false
			if runes == n {
				return strings.TrimSpace(b.String()) + "…"
			}
		}
		b.WriteRune(r)
		runes++
		started = true
	}
	return b.String()
}

// FirstLine returns the trimmed first line of s.
func FirstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(l)
}

// Bounded keeps the last 8000 runes of long output text.
func Bounded(text string) string {
	const limit = 8000
	if len(text) <= limit {
		return text
	}
	i := len(text)
	for count := 0; count < limit && i > 0; count++ {
		_, size := utf8.DecodeLastRuneInString(text[:i])
		i -= size
	}
	if i == 0 {
		return text
	}
	return "[earlier output omitted]\n" + text[i:]
}

// LastLine is the last line of s that says something.
func LastLine(s string) string {
	s = strings.TrimSpace(s)
	for s != "" {
		i := strings.LastIndexByte(s, '\n')
		if i < 0 {
			return strings.TrimSpace(s)
		}
		if l := strings.TrimSpace(s[i+1:]); l != "" {
			return l
		}
		s = s[:i]
	}
	return ""
}
