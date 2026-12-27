package textutil

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipRunes(t *testing.T) {
	if got := ClipRunes("hello", 5); got != "hello" {
		t.Fatalf("got %q", got)
	}
	if got := ClipRunes("hello world", 5); got != "hello…" {
		t.Fatalf("got %q", got)
	}
	if got := ClipRunes("你好世界", 4); got != "你好世界" {
		t.Fatalf("got %q", got)
	}
	if got := ClipRunes("你好世界！", 4); got != "你好世界…" {
		t.Fatalf("got %q", got)
	}
	if got := ClipRunes("", 0); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := ClipRunes("a", 0); got != "…" {
		t.Fatalf("got %q", got)
	}
	for _, raw := range []string{"\xffbad", "prefix\xfe\xffsuffix", "你好\xff世界"} {
		for _, limit := range []int{3, 10, 80} {
			got := ClipRunes(raw, limit)
			if !utf8.ValidString(got) {
				t.Fatalf("ClipRunes(%q, %d) returned invalid UTF-8: %q", raw, limit, got)
			}
			gotCompact := CompactClip(raw, limit)
			if !utf8.ValidString(gotCompact) {
				t.Fatalf("CompactClip(%q, %d) returned invalid UTF-8: %q", raw, limit, gotCompact)
			}
		}
	}
}

func TestCompact(t *testing.T) {
	cases := [][2]string{
		{"", ""},
		{"   \t\n ", ""},
		{"already clean", "already clean"},
		{"  hello\t\n  world  ", "hello world"},
		{"你好\u3000世界  foo", "你好 世界 foo"},
	}
	for _, tc := range cases {
		if got := Compact(tc[0]); got != tc[1] {
			t.Errorf("Compact(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
	if got := CompactClip("  hello\t\n  world   from   miya ", 11); got != "hello world…" {
		t.Errorf("CompactClip = %q", got)
	}
	if got := CompactClip("  你好\n世界  ", 4); got != "你好 世…" {
		t.Errorf("CompactClip CJK = %q", got)
	}
	if got := CompactClip("short", 10); got != "short" {
		t.Errorf("CompactClip short = %q", got)
	}
}

func TestBoundedAndLastLine(t *testing.T) {
	exact := strings.Repeat("你", 8000)
	if got := Bounded(exact); got != exact {
		t.Fatalf("exact 8000 runes should not be truncated")
	}
	over := "a" + exact
	want := "[earlier output omitted]\n" + exact
	if got := Bounded(over); got != want {
		t.Fatalf("unexpected Bounded output len=%d", len(got))
	}
	if got := LastLine("one\n\n  two  \n\n"); got != "two" {
		t.Fatalf("LastLine = %q", got)
	}
	if got := LastLine("   \n\t "); got != "" {
		t.Fatalf("LastLine empty = %q", got)
	}
}

func TestSameJSONAndNewID(t *testing.T) {
	if !SameJSON(json.RawMessage(`{"a": 1}`), json.RawMessage(`{"a":1}`)) {
		t.Fatal("SameJSON should ignore whitespace")
	}
	if SameJSON(json.RawMessage(`{"a":1}`), json.RawMessage(`{"a":2}`)) {
		t.Fatal("SameJSON should detect difference")
	}
	id := NewID()
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		t.Fatalf("bad UUID: %q", id)
	}
}
