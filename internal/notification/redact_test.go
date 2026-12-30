package notification

import (
	"strings"
	"testing"

	"miya/internal/chat/model"
	"miya/internal/interaction"
)

func TestRedactSensitive(t *testing.T) {
	cases := []struct {
		in      string
		forbid  []string
		contain []string
	}{
		{
			in:      `curl -H "Authorization: Bearer sk-live-secret123456789" https://api.example.com/status`,
			forbid:  []string{"sk-live-secret123456789"},
			contain: []string{"Authorization: Bearer [REDACTED]", "https://api.example.com/status"},
		},
		{
			in:      `psql postgres://admin:supersecretpass@db.prod.local:5432/app -c "SELECT 1"`,
			forbid:  []string{"supersecretpass"},
			contain: []string{"postgres://admin:[REDACTED]@db.prod.local:5432/app"},
		},
		{
			in:      `API_KEY=ghp_1234567890abcdef123456 token=mysecretvalue123 --password topsecret`,
			forbid:  []string{"ghp_1234567890abcdef123456", "mysecretvalue123", "topsecret"},
			contain: []string{"[REDACTED]"},
		},
	}
	for _, tc := range cases {
		got := RedactSensitive(tc.in)
		for _, f := range tc.forbid {
			if strings.Contains(got, f) {
				t.Fatalf("RedactSensitive(%q) leaked %q -> %q", tc.in, f, got)
			}
		}
		for _, c := range tc.contain {
			if !strings.Contains(got, c) {
				t.Fatalf("RedactSensitive(%q) missing %q -> %q", tc.in, c, got)
			}
		}
	}

	notice := Approval(model.Thread{ID: 9, Title: "SubAPI"}, interaction.Request{
		Method:  "item/commandExecution/requestApproval",
		Command: `curl -H "X-API-Key: super_secret_token_999" https://api.subapi.dev/health`,
	})
	if strings.Contains(notice.Body, "super_secret_token_999") {
		t.Fatalf("Approval notice leaked secret: %q", notice.Body)
	}
}
