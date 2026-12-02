package quota

import (
	"context"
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

func fakeAgy(t *testing.T, output string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell launcher")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "agy")
	script := `#!/bin/sh
[ "$#" -eq 4 ] && [ "$1" = "-p" ] && [ "$2" = "/usage" ] && [ "$3" = "--output-format" ] && [ "$4" = "json" ] || exit 2
cat <<'EOF_USAGE'
` + output + `
EOF_USAGE
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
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
			fakeAgy(t, usageReply(tc.groups))
			p := Provider{}
			r, err := p.Read(context.Background())
			if err != nil || p.ID() != catalog.For(catalog.Antigravity).UsageID || p.ID() == "" || r.Agent != p.ID() || r.Plan != "" || r.Resets != nil || len(r.Windows) != len(tc.want) {
				t.Fatalf("reading = %+v, err = %v", r, err)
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
	for _, tc := range []struct{ name, output, message string }{
		{"failed status", strings.Replace(usageReply(geminiGroup), "SUCCESS", "ERROR", 1), "Antigravity returned no quota"},
		{"missing data", `{"status":"SUCCESS","command":{"name":"usage"}}`, "Antigravity returned no quota"},
		{"non JSON", "You must first sign in to Antigravity", "Unrecognized Antigravity usage data"},
		{"empty groups", usageReply(""), "quota is unavailable"},
		{"missing fraction", usageReply(`{"buckets":[{"window":"5h"}]}`), "quota is unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeAgy(t, tc.output)
			r, err := (Provider{}).Read(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.message) || len(r.Windows) != 0 {
				t.Fatalf("reading = %+v, err = %v, want %q", r, err, tc.message)
			}
		})
	}
}
