package desktopui

import "testing"

func TestQuotedDraft(t *testing.T) {
	for _, tc := range []struct{ draft, selection, want string }{
		{"", "one line", "> one line\n\n"},
		{"", "first\n\nsecond\n", "> first\n>\n> second\n\n"},
		{"my note\n", "quoted", "my note\n\n> quoted\n\n"},
	} {
		if got := quotedDraft(tc.draft, tc.selection); got != tc.want {
			t.Errorf("quotedDraft(%q, %q) = %q, want %q", tc.draft, tc.selection, got, tc.want)
		}
	}
}
