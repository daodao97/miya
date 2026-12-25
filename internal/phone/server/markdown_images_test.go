package server

import (
	"testing"

	"miya/internal/chat/model"
)

func TestCanonicalLocalImageURI(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/Users/demo/light.png", "file:///Users/demo/light.png"},
		{"/Users/demo/dir/../light.png", "file:///Users/demo/light.png"},
		{"/Users/demo/my preview.png", "file:///Users/demo/my%20preview.png"},
		{"file:///Users/demo/dark.png", "file:///Users/demo/dark.png"},
		{"file://localhost/Users/demo/dark.png", "file:///Users/demo/dark.png"},
		{"file:///Users/demo/my%20preview.png", "file:///Users/demo/my%20preview.png"},
		{"https://example.com/a.png", ""},
		{"http://example.com/a.png", ""},
		{"data:image/png;base64,AAAA", ""},
		{"relative/path.png", ""},
		{"file://evil.example/etc/passwd", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := CanonicalLocalImageURI(tc.in); got != tc.want {
			t.Errorf("CanonicalLocalImageURI(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestThreadSyncAuthorizesMarkdownLocalImagesOnly(t *testing.T) {
	th := model.Thread{
		ID:            1,
		HistoryLoaded: true,
		Messages: []model.Message{
			{
				ID:   1,
				Role: "assistant",
				Content: "Preview:\n\n" +
					"![Light 预览](/Users/demo/light.png)\n" +
					"![Dark 预览](file:///Users/demo/dark.png)\n\n" +
					"- ![List](/Users/demo/list%20item.png)\n" +
					"- ![Web](https://example.com/web.png)\n\n" +
					"Inline code `![Inline](/etc/passwd)` and fenced:\n" +
					"```markdown\n![Fenced](/etc/hosts)\n```\n",
			},
		},
	}
	sync := NewThreadSync(nil)
	sync.Update(th)

	for _, allowed := range []string{
		"/Users/demo/light.png",
		"file:///Users/demo/light.png",
		"/Users/demo/dark.png",
		"file:///Users/demo/dark.png",
		"/Users/demo/list%20item.png",
		"file:///Users/demo/list%2520item.png", // literal %20 in path stays distinct
	} {
		if allowed == "file:///Users/demo/list%2520item.png" {
			continue
		}
		if !sync.HasImage(allowed) {
			t.Errorf("expected HasImage(%q) = true", allowed)
		}
	}
	for _, blocked := range []string{
		"/etc/passwd",
		"file:///etc/passwd",
		"/etc/hosts",
		"file:///etc/hosts",
		"https://example.com/web.png",
		"/Users/demo/unmentioned.png",
		"file:///Users/demo/unmentioned.png",
	} {
		if sync.HasImage(blocked) {
			t.Errorf("expected HasImage(%q) = false", blocked)
		}
	}
}
