package automation

import (
	"testing"
	"time"
)

func BenchmarkCronNext(b *testing.B) {
	specs := []struct {
		name string
		spec string
	}{
		{"every_59m", "59 23 * * *"},
		{"leap_day", "59 23 29 2 *"},
		{"weekday_late", "45 18 * * 5"},
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range specs {
		c, err := ParseCron(tc.spec)
		if err != nil {
			b.Fatalf("ParseCron(%q): %v", tc.spec, err)
		}
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if c.Next(base).IsZero() {
					b.Fatal("unexpected zero time")
				}
			}
		})
	}
}
