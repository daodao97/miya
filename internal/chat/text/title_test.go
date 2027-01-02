package text

import "testing"

func TestCleanDisplayTitle(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/Users/daodao/work/github/bihu/wild", "bihu/wild"},
		{"/Users/daodao/work/github/bihu/wild...", "bihu/wild"},
		{"/Users/daodao/work/github/miya/internal/ui/app.go 修复卡顿", "ui/app.go · 修复卡顿"},
		{"## **Fix** `auth` retry bug", "Fix auth retry bug"},
		{"/review check diff", "/review check diff"},
		{"https://example.com/a/b/c/d/e", "https://example.com/a/b/c/d/e"},
	}
	for _, tc := range cases {
		if got := CleanDisplayTitle(tc.in); got != tc.want {
			t.Errorf("CleanDisplayTitle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
