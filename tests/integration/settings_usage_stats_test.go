package integration

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	desktopui "miya/internal/ui"
	"miya/internal/usagestats"
	"miya/internal/widgets"
	"miya/locales"
)

func sampleUsageReport(now time.Time) usagestats.Report {
	local := now.In(time.Local)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	var buckets []usagestats.Bucket

	// Spread realistic multi-agent, multi-model activity across ~120 days so the
	// heatmap displays rich variation and streaks.
	for i := 0; i < 120; i++ {
		if i > 6 && (i%5 == 0 || i%11 == 0) {
			continue
		}
		day := today.AddDate(0, 0, -i).Format("2006-01-02")
		scale := int64(1 + (i*7)%5)
		if i == 1 || i == 4 || i == 18 {
			scale = 8
		}
		buckets = append(buckets,
			usagestats.Bucket{
				Date:   day,
				Agent:  catalog.Claude,
				Model:  "claude-opus-5-5",
				Priced: true,
				Counts: usagestats.TokenCounts{
					InputTokens:      85_000 * scale,
					CacheReadTokens:  1_950_000 * scale,
					CacheWriteTokens: 120_000 * scale,
					OutputTokens:     42_000 * scale,
					Requests:         int(12 * scale),
					CostUSD:          2.17 * float64(scale),
					CacheSavedUSD:    7.41 * float64(scale),
				},
			},
		)
		if i%2 == 0 {
			buckets = append(buckets,
				usagestats.Bucket{
					Date:   day,
					Agent:  catalog.Codex,
					Model:  "gpt-6.3-astra",
					Priced: true,
					Counts: usagestats.TokenCounts{
						InputTokens:     140_000 * scale,
						CacheReadTokens: 1_280_000 * scale,
						OutputTokens:    28_000 * scale,
						Requests:        int(9 * scale),
						CostUSD:         2.75 * float64(scale),
						CacheSavedUSD:   9.73 * float64(scale),
					},
				},
			)
		}
		if i%3 == 0 {
			buckets = append(buckets,
				usagestats.Bucket{
					Date:   day,
					Agent:  catalog.Antigravity,
					Model:  "gemini-4-neon-high",
					Priced: true,
					Counts: usagestats.TokenCounts{
						InputTokens:     95_000 * scale,
						CacheReadTokens: 640_000 * scale,
						OutputTokens:    19_000 * scale,
						Requests:        int(6 * scale),
						CostUSD:         0.67 * float64(scale),
						CacheSavedUSD:   1.82 * float64(scale),
					},
				},
			)
		}
		if i%4 == 0 {
			buckets = append(buckets,
				usagestats.Bucket{
					Date:   day,
					Agent:  catalog.Pi,
					Model:  "deepseek-v4-pro",
					Priced: true,
					Counts: usagestats.TokenCounts{
						InputTokens:     110_000 * scale,
						CacheReadTokens: 420_000 * scale,
						OutputTokens:    24_000 * scale,
						Requests:        int(5 * scale),
						CostUSD:         0.14 * float64(scale),
						CacheSavedUSD:   0.20 * float64(scale),
					},
				},
			)
		}
	}

	return usagestats.Report{
		GeneratedAt:   now,
		FilesScanned:  184,
		Buckets:       buckets,
		PricingLoaded: true,
	}
}

func TestSettingsBrowserMovedToAdvancedAndUsageTab(t *testing.T) {
	app, tt := testApp(t)
	t.Cleanup(func() {
		widgets.ApplyDesktopPalette(false)
		locales.SetCurrent("en")
	})

	now := time.Date(2026, 12, 24, 16, 0, 0, 0, time.Local)
	app.SetUsageStatsReport(sampleUsageReport(now), now)
	app.Section = "Settings"
	app.SettingsTab = desktopui.AdvancedSettingsTab
	app.Refresh()
	tt.Resize(900, 1100)
	tt.Frame()
	tt.Frame()

	// Browser should not be a top-level Settings toolbar tab.
	if _, ok := tt.Find("Browser"); ok {
		t.Fatal("Browser should no longer be a top-level Settings toolbar tab")
	}
	// Usage should be a top-level Settings toolbar tab.
	if _, ok := tt.Find("Usage"); !ok {
		t.Fatal("Usage tab is missing from the Settings toolbar")
	}
	// On macOS, Chrome cookies settings live inside Advanced.
	if runtime.GOOS == "darwin" {
		if !tt.HasText("Chrome cookies") || !tt.HasText("Enable Chrome cookie sync") {
			t.Fatalf("Advanced tab missing Chrome cookies section: %q", tt.Texts())
		}
	}

	// Switch to Usage tab via toolbar click.
	tt.Click("Usage")
	tt.Frame()
	tt.Frame()
	if app.SettingsTab != desktopui.UsageSettingsTab {
		t.Fatalf("SettingsTab = %d, want UsageSettingsTab (%d)", app.SettingsTab, desktopui.UsageSettingsTab)
	}
	for _, want := range []string{
		"Estimated cost",
		"Total tokens",
		"Cache hit rate",
		"Active days",
		"Activity heatmap",
		"Usage by model",
		"Usage by agent",
		"claude-opus-5-5",
		"gpt-6.3-astra",
		"gemini-4-neon-high",
		"deepseek-v4-pro",
	} {
		if !tt.HasText(want) {
			t.Fatalf("Usage tab missing %q; texts=%q", want, tt.Texts())
		}
	}

	// Verify range switching updates the view cleanly.
	tt.Click("7 days")
	tt.Frame()
	if !tt.HasText("7 days") || !tt.HasText("claude-opus-5-5") {
		t.Fatal("switching to 7 days broke Usage tab rendering")
	}
}

func TestSettingsUsageAndAdvancedSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 24, 16, 0, 0, 0, time.Local)
	report := sampleUsageReport(now)

	for _, lang := range []string{"zh-Hans", "en"} {
		for _, appearance := range []string{"light", "dark"} {
			app, tt := testApp(t)
			t.Cleanup(func() {
				widgets.ApplyDesktopPalette(false)
				locales.SetCurrent("en")
			})
			tt.SetLocale(lang)
			app.Appearance = appearance
			app.Sidebar = false
			app.SetUsageStatsReport(report, now)
			app.Section = "Settings"
			tt.Resize(780, 1220)

			app.SettingsTab = desktopui.UsageSettingsTab
			app.Refresh()
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			saveReconnectSnapshot(t, tt, fmt.Sprintf("settings-usage-%s-%s", lang, appearance))

			app.SettingsTab = desktopui.AdvancedSettingsTab
			app.Refresh()
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			saveReconnectSnapshot(t, tt, fmt.Sprintf("settings-advanced-%s-%s", lang, appearance))
		}
	}
}
