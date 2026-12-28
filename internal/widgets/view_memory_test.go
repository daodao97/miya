package widgets

import (
	"testing"
	"time"

	"miya/locales"
)

func TestMemoryPeriodOmitsUnavailableDates(t *testing.T) {
	previous := locales.Current()
	t.Cleanup(func() { locales.SetCurrent(previous) })
	start := time.Date(2026, 4, 18, 9, 20, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	for _, lang := range []struct{ id, since, expires string }{
		{"en", "As of 2026-04-18 09:20", "Expires 2026-04-19 09:20"},
		{"zh-Hans", "信息时间 2026-04-18 09:20", "有效期 2026-04-19 09:20"},
	} {
		locales.SetCurrent(lang.id)
		for _, multiline := range []bool{false, true} {
			sep := " · "
			if multiline {
				sep = "\n"
			}
			for _, tc := range []struct {
				observed, until time.Time
				want            string
			}{
				{time.Time{}, time.Time{}, ""},
				{start, time.Time{}, lang.since},
				{time.Time{}, end, lang.expires},
				{start, end, lang.since + sep + lang.expires},
			} {
				if got := MemoryPeriod(tc.observed, tc.until, multiline); got != tc.want {
					t.Errorf("MemoryPeriod(%s, multiline=%t) = %q, want %q", lang.id, multiline, got, tc.want)
				}
			}
		}
	}
}
