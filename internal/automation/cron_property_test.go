package automation

import (
	"fmt"
	"math/rand"
	"testing"
	"time"
)

func matchesCron(c Cron, t time.Time) bool {
	if c.month&(1<<uint(t.Month())) == 0 {
		return false
	}
	if !c.dayMatches(t) {
		return false
	}
	if c.hour&(1<<uint(t.Hour())) == 0 {
		return false
	}
	if c.minute&(1<<uint(t.Minute())) == 0 {
		return false
	}
	return true
}

func bruteNextCron(c Cron, after time.Time, maxMinutes int) time.Time {
	t := after.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < maxMinutes; i++ {
		if matchesCron(c, t) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

// TestCronNextEquivalenceAndMinimality proves that the bit-jumping Cron.Next
// returns the exact first matching minute after `after` (equivalent to
// minute-by-minute brute force) and obeys strict monotonicity.
func TestCronNextEquivalenceAndMinimality(t *testing.T) {
	rng := rand.New(rand.NewSource(20261208))
	minSpecs := []string{"*", "0", "59", "*/15", "5,25,55", "10-12"}
	hrSpecs := []string{"*", "0", "23", "*/6", "9,17", "8-10"}
	domSpecs := []string{"*", "1", "15", "28", "31", "1-3"}
	monSpecs := []string{"*", "1", "2", "12", "jan,jun,dec", "*/3"}
	dowSpecs := []string{"*", "0", "7", "mon-fri", "sat,sun", "1,3,5"}

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 150; i++ {
		spec := fmt.Sprintf("%s %s %s %s %s",
			minSpecs[rng.Intn(len(minSpecs))],
			hrSpecs[rng.Intn(len(hrSpecs))],
			domSpecs[rng.Intn(len(domSpecs))],
			monSpecs[rng.Intn(len(monSpecs))],
			dowSpecs[rng.Intn(len(dowSpecs))],
		)
		c, err := ParseCron(spec)
		if err != nil {
			t.Fatalf("ParseCron(%q) unexpected error: %v", spec, err)
		}
		after := base.Add(time.Duration(rng.Intn(365*24*60)) * time.Minute)
		got := c.Next(after)

		// Compare against brute force over 45 days (64,800 minutes) when within range.
		brute := bruteNextCron(c, after, 45*24*60)
		if !brute.IsZero() && !got.Equal(brute) {
			t.Fatalf("spec=%q after=%s: Next=%s != brute=%s", spec, after, got, brute)
		}
		if !got.IsZero() {
			if !got.After(after) {
				t.Fatalf("spec=%q: Next(%s)=%s is not strictly after", spec, after, got)
			}
			if !matchesCron(c, got) {
				t.Fatalf("spec=%q: Next(%s)=%s does not satisfy cron mask", spec, after, got)
			}
			// Minimality: the immediately preceding minute must NOT match (unless it is <= after).
			prev := got.Add(-time.Minute)
			if prev.After(after) && matchesCron(c, prev) {
				t.Fatalf("spec=%q: Next(%s)=%s skipped matching minute %s", spec, after, got, prev)
			}
		}
	}

	// Impossible calendar date (Feb 31) must return zero time without hanging.
	impossible, err := ParseCron("0 0 31 2 *")
	if err != nil {
		t.Fatal(err)
	}
	if got := impossible.Next(base); !got.IsZero() {
		t.Fatalf("expected zero for Feb 31, got %s", got)
	}

	// Leap day (Feb 29) from 2026 must land on 2028-02-29.
	leap, err := ParseCron("59 23 29 2 *")
	if err != nil {
		t.Fatal(err)
	}
	wantLeap := time.Date(2028, 2, 29, 23, 59, 0, 0, time.UTC)
	if got := leap.Next(base); !got.Equal(wantLeap) {
		t.Fatalf("leap day: got %s, want %s", got, wantLeap)
	}
}

// TestCronFieldNameScopeIsolation proves that month names are only accepted
// in the month field and weekday names only in the weekday field.
func TestCronFieldNameScopeIsolation(t *testing.T) {
	invalid := []string{
		"jan * * * *",
		"* feb * * *",
		"* * mar * *",
		"* * * * feb",
		"* * * * jul",
		"sun * * * *",
		"* mon * * *",
		"* * tue * *",
		"* * * wed *",
	}
	for _, spec := range invalid {
		if _, err := ParseCron(spec); err == nil {
			t.Fatalf("ParseCron(%q) succeeded, expected field-scope rejection", spec)
		}
	}
}
