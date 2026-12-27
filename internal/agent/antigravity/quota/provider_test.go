package quota

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/quota"
)

const geminiGroup = `{"name":"Gemini Models","description":"Models within this group: Gemini 4 Hydrogen","buckets":[
	{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.996981680393219,"reset_time":"2026-12-09T07:35:23Z"},
	{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.9879266619682312,"reset_time":"2026-12-02T12:35:23Z"}
]}`

func usageReply(groups string) string {
	return `{"conversation_id":"","status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t100%\t2026-12-09T07:35:23Z\n","duration_seconds":0,"num_turns":0,"usage":{},
		"command":{"name":"usage","data":{"description":"Within each group, models share a weekly limit and a 5-hour limit.","groups":[` + groups + `]}}}`
}

func fakeAgy(t *testing.T, output string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell launcher")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "agy")
	t.Setenv("MIYA_TEST_AGY_LAUNCH", filepath.Join(dir, "launched"))
	script := `#!/bin/sh
printf "%s\n" "$*" >> "$MIYA_TEST_AGY_LAUNCH"
if [ "$*" = "login --status" ]; then
  [ "$AGY_CLI_DISABLE_AUTO_UPDATE" = true ] || exit 2
  if [ -n "$MIYA_TEST_AGY_STATUS_EXIT" ]; then
    printf '%s\n' "$MIYA_TEST_AGY_STATUS" >&2
    exit "$MIYA_TEST_AGY_STATUS_EXIT"
  fi
  printf '%s\n' "$MIYA_TEST_AGY_STATUS"
  exit 0
fi
if [ "$1" = "acp" ] && [ -n "$MIYA_TEST_AGY_ACP" ]; then
  exec sh "$MIYA_TEST_AGY_ACP"
fi
[ "$#" -eq 2 ] && [ "$1" = "usage" ] && [ "$2" = "--json" ] || exit 2
cat <<'EOF_USAGE'
` + output + `
EOF_USAGE
exit "${MIYA_TEST_AGY_EXIT:-0}"
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return path
}

func setUpToken(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ANTIGRAVITY_GEMINI_DIR", dir)
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")
	token := filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token")
	if err := os.MkdirAll(filepath.Dir(token), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return token
}

func TestProviderReadsUsage(t *testing.T) {
	weekly := time.Date(2026, 12, 9, 7, 35, 23, 0, time.UTC)
	short := time.Date(2026, 12, 2, 12, 35, 23, 0, time.UTC)
	for _, tc := range []struct {
		name, groups string
		want         []quota.Window
	}{
		{
			name:   "single group",
			groups: geminiGroup,
			want: []quota.Window{
				{Name: "7 days", Used: 0.3018319606781, DurationMins: 10080, ResetsAt: weekly.Unix(), Reset: weekly.Local().Format("01-02 15:04")},
				{Name: "5 hours", Used: 1.20733380317688, DurationMins: 300, ResetsAt: short.Unix(), Reset: short.Local().Format("01-02 15:04")},
			},
		},
		{
			name: "multiple groups",
			groups: `{"name":"First","buckets":[{"name":"Short","window":"5h","remaining_fraction":1}]},
				{"name":"Second","buckets":[{"name":"Short","window":"5h","remaining_fraction":0},
					{"name":"Daily Limit Remaining","window":"daily","remaining_fraction":0.75,"reset_time":"invalid"}]}`,
			want: []quota.Window{
				{Name: "First · 5 hours", DurationMins: 300},
				{Name: "Second · 5 hours", Used: 100, DurationMins: 300},
				{Name: "Second · Daily Limit Remaining", Used: 25},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setUpToken(t)
			fakeAgy(t, usageReply(tc.groups))
			p := Provider{}
			r, err := p.Read(context.Background())
			if err != nil || p.ID() != catalog.For(catalog.Antigravity).UsageID || p.ID() == "" || r.Agent != p.ID() || !r.SignedIn || r.Plan != "" || r.Resets != nil || len(r.Windows) != len(tc.want) {
				t.Fatalf("reading = %+v, err = %v", r, err)
			}
			calls, err := os.ReadFile(os.Getenv("MIYA_TEST_AGY_LAUNCH"))
			if err != nil || string(calls) != "usage --json\n" {
				t.Fatalf("agy calls = %q, err = %v", calls, err)
			}
			for i, got := range r.Windows {
				want := tc.want[i]
				if math.Abs(got.Used-want.Used) > 1e-9 || got.Name != want.Name || got.DurationMins != want.DurationMins || got.ResetsAt != want.ResetsAt || got.Reset != want.Reset {
					t.Errorf("window %d = %+v, want %+v", i, got, want)
				}
			}
		})
	}
}

func TestProviderRejectsUnavailableUsage(t *testing.T) {
	for _, tc := range []struct {
		name, output, message string
		signedIn              bool
	}{
		{"failed status", strings.Replace(usageReply(geminiGroup), "SUCCESS", "ERROR", 1), "Antigravity returned no quota", false},
		{"missing data", `{"status":"SUCCESS","command":{"name":"usage"}}`, "Antigravity returned no quota", false},
		{"non JSON", "You must first sign in to Antigravity", "Unrecognized Antigravity usage data", false},
		{"empty groups", usageReply(""), "quota is unavailable", true},
		{"missing fraction", usageReply(`{"buckets":[{"window":"5h"}]}`), "quota is unavailable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setUpToken(t)
			fakeAgy(t, tc.output)
			r, err := (Provider{}).Read(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.message) || r.SignedIn != tc.signedIn || len(r.Windows) != 0 {
				t.Fatalf("reading = %+v, err = %v, want %q", r, err, tc.message)
			}
		})
	}
}

func TestAntigravityProbesDoNotLaunchCLIAfterSignOut(t *testing.T) {
	token := setUpToken(t)
	binary := fakeAgy(t, usageReply(geminiGroup))
	ctx := context.Background()

	if !SignedIn(ctx, binary) {
		t.Fatal("existing token did not count as signed in")
	}
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	if SignedIn(ctx, binary) {
		t.Fatal("account check still reported signed in after token removal")
	}
	if r, err := (Provider{}).Read(ctx); !errors.Is(err, errUsageUnavailable) || r.SignedIn || len(r.Windows) != 0 {
		t.Fatalf("reading = %+v, err = %v", r, err)
	}
	if r, err := (Provider{}).ReadWithAccount(ctx); !errors.Is(err, errUsageUnavailable) || r.Account != "" || r.Plan != "" {
		t.Fatalf("subscription = %+v, err = %v", r, err)
	}
	if _, err := os.Stat(os.Getenv("MIYA_TEST_AGY_LAUNCH")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("agy launch marker stat = %v, want file not found", err)
	}
}

func TestProviderDoesNotRetryUsageAfterCLIRejectsLogin(t *testing.T) {
	setUpToken(t)
	fakeAgy(t, "Please sign in to view account usage.")
	t.Setenv("MIYA_TEST_AGY_EXIT", "1")

	if r, err := (Provider{}).Read(t.Context()); !errors.Is(err, errUsageUnavailable) || r.SignedIn {
		t.Fatalf("reading = %+v, err = %v", r, err)
	}
	calls, err := os.ReadFile(os.Getenv("MIYA_TEST_AGY_LAUNCH"))
	if err != nil || string(calls) != "usage --json\n" {
		t.Fatalf("agy calls = %q, err = %v", calls, err)
	}
}

func TestLoginStatusNeverGuessesEmailFromGemini(t *testing.T) {
	setUpToken(t)
	binary := fakeAgy(t, "")
	if err := os.WriteFile(filepath.Join(os.Getenv("ANTIGRAVITY_GEMINI_DIR"), "google_accounts.json"), []byte(`{"active":"stale@example.invalid"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, status, exit string
		signedIn           bool
		want               string
	}{
		{"signed in", "Signed in as active+dev@example.invalid (Google OAuth).", "", true, "active+dev@example.invalid"},
		{"missing email", "Signed in (Google OAuth).", "", true, ""},
		{"invalid email", "Signed in as not-an-email (Google OAuth).", "", true, ""},
		{"diagnostic", "Warning: stale@example.invalid", "", true, ""},
		{"unsupported flag", "Error: unknown flag: --status", "1", true, ""},
		{"signed out", "", "1", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MIYA_TEST_AGY_STATUS", tc.status)
			t.Setenv("MIYA_TEST_AGY_STATUS_EXIT", tc.exit)
			if ok, email := LoginStatusWithEnv(t.Context(), binary, nil); ok != tc.signedIn || email != tc.want {
				t.Fatalf("signed in = %v, email = %q, want %v, %q", ok, email, tc.signedIn, tc.want)
			}
		})
	}
}

func TestAntigravitySubscriptionsReadActiveEmailAndActualTier(t *testing.T) {
	setUpToken(t)
	fakeAgy(t, usageReply(geminiGroup))
	dir := os.Getenv("ANTIGRAVITY_GEMINI_DIR")
	t.Setenv("MIYA_TEST_AGY_STATUS", "Signed in as active@example.invalid (Google OAuth).")
	const acp = `test "$AGY_CLI_DISABLE_AUTO_UPDATE" = true || exit 1
IFS= read -r req && case "$req" in *'"method":"initialize"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"close":{}},"_meta":{"antigravity":{"tier":true}}}}}'
IFS= read -r req && case "$req" in *'"method":"session/new"'*) ;; *) exit 1 ;; esac
printf '%s\n' '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"test","_meta":{"antigravity":{"tier":{"name":"Google AI Ultra"}}}}}'
IFS= read -r req && case "$req" in *'"method":"session/close"'*) ;; *) exit 1 ;; esac
printf '%s\n' 'closed' >> "$MIYA_TEST_AGY_LAUNCH"
printf '%s\n' '{"jsonrpc":"2.0","id":3,"result":{}}'
`
	fixture := filepath.Join(dir, "acp.sh")
	if err := os.WriteFile(fixture, []byte(acp), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIYA_TEST_AGY_ACP", fixture)
	service := quota.NewService(Provider{})
	for _, r := range service.ReadSubscriptions(t.Context(), []string{catalog.Antigravity}) {
		if r.Agent != catalog.Antigravity {
			continue
		}
		if r.Account != "active@example.invalid" || r.Plan != "Google AI Ultra" || len(r.Windows) != 2 || r.Error != "" {
			t.Fatalf("unexpected Antigravity subscription: %+v", r)
		}
		calls, err := os.ReadFile(os.Getenv("MIYA_TEST_AGY_LAUNCH"))
		if err != nil || !strings.HasSuffix(string(calls), "closed\n") {
			t.Fatalf("empty ACP session was not closed: %q, %v", calls, err)
		}
		return
	}
	t.Fatal("missing Antigravity subscription")
}
