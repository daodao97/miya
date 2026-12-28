package integration

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	agentusage "miya/internal/agent/quota"
	desktopui "miya/internal/ui"
	"miya/internal/widgets"
)

func TestUsageTimeProgress(t *testing.T) {
	now := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		mins  int64
		reset time.Time
		want  float64
		valid bool
	}{
		{"five hours", 300, now.Add(207 * time.Minute), 31, true},
		{"week", 10080, now.Add(84 * time.Hour), 50, true},
		{"before start", 300, now.Add(6 * time.Hour), 0, true},
		{"reset reached", 300, now, 100, true},
		{"stale window", 300, now.Add(-time.Hour), 100, true},
		{"missing duration", 0, now.Add(time.Hour), 0, false},
		{"invalid duration", -1, now.Add(time.Hour), 0, false},
		{"missing reset", 300, time.Time{}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reset := int64(0)
			if !tc.reset.IsZero() {
				reset = tc.reset.Unix()
			}
			got, valid := agentusage.TimeProgress(agentusage.Window{DurationMins: tc.mins, ResetsAt: reset}, now)
			if valid != tc.valid || math.Abs(got-tc.want) > 0.001 {
				t.Fatalf("got %v, %v; want %v, %v", got, valid, tc.want, tc.valid)
			}
		})
	}
	if desktopui.UsagePaceText(2, 31) != "Steady pace 31% · 29 points under" || desktopui.UsagePaceText(60, 40) != "Steady pace 40% · 20 points over" || desktopui.UsagePaceText(31, 31) != "Steady pace 31% · On pace" {
		t.Fatal("pacing comparison has the wrong direction")
	}
}

func TestUsagePanelTimeMarkerAndRefresh(t *testing.T) {
	app := usageFixture()
	var now time.Time
	tt := ui.NewTester(func() {
		now = ui.Current().Now()
		app.Usage.Readings[0].Windows = []agentusage.Window{
			{Name: "5 hours", Used: 2, DurationMins: 300, ResetsAt: now.Add(207 * time.Minute).Unix(), Reset: now.Add(207 * time.Minute).Format("01-02 15:04")},
			{Name: "7 days", Used: 60, DurationMins: 10080, ResetsAt: now.Add(100 * time.Hour).Unix(), Reset: now.Add(100 * time.Hour).Format("01-02 15:04")},
		}
		app.UsagePanelView()
	}, float32(desktopui.UsagePanelWidth), float32(app.Usage.Height()))
	defer tt.Close()
	if !tt.HasText("2% used") || !tt.HasText("Steady pace 31% · 29 points under") {
		t.Fatalf("missing pacing: %q", tt.Texts())
	}
	track, trackOK := tt.Find("Quota progress 5 hours")
	pace, paceOK := tt.Find("Steady pace 31% · 29 points under")
	reset, resetOK := tt.Find(app.Usage.Readings[0].Windows[0].Reset + " reset")
	if !paceOK || !resetOK || reset.Y+reset.H > track.Y || pace.Y < track.Y+track.H || pace.W < track.W-1 {
		t.Fatalf("reset and pace should be on opposite sides of the bar: reset=%v progress=%v pace=%v", reset, track, pace)
	}
	marker, markerOK := tt.Find("Time progress 5 hours")
	if !trackOK || !markerOK || math.Abs(float64((marker.X+marker.W/2-track.X)/track.W)-0.31) > 0.01 || marker.Y < track.Y || marker.Y+marker.H > track.Y+track.H {
		t.Fatalf("time marker is misplaced: track=%v marker=%v", track, marker)
	}
	pixel := tt.Image().RGBAAt(int(marker.X+marker.W/2), int(marker.Y+marker.H/2))
	if pixel.R != widgets.DesktopLight.Ink.R || pixel.G != widgets.DesktopLight.Ink.G || pixel.B != widgets.DesktopLight.Ink.B {
		t.Fatalf("time marker did not paint over the track: marker=%v pixel=%v", marker, pixel)
	}
	assertUsageControls(t, tt, app.Usage.Height())
	saveUsageImage(t, tt, "usage-time-light")
	tt.SetDark(true)
	tt.Advance(time.Second)
	saveUsageImage(t, tt, "usage-time-dark")
	pixel = tt.Image().RGBAAt(int(marker.X+marker.W/2), int(marker.Y+marker.H/2))
	if pixel.R != widgets.DesktopDark.Ink.R || pixel.G != widgets.DesktopDark.Ink.G || pixel.B != widgets.DesktopDark.Ink.B {
		t.Fatalf("time marker did not follow the panel appearance: %v", pixel)
	}
	tt.Advance(30 * time.Minute)
	after, _ := tt.Find("Time progress 5 hours")
	if after.X <= marker.X+20 || !tt.HasText("Steady pace 41% · 39 points under") {
		t.Fatalf("time progress did not advance while the panel stayed open: before=%v after=%v texts=%q", marker, after, tt.Texts())
	}
	app.Usage.Readings[0].Windows[0].ResetsAt = 0
	app.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Time progress 5 hours"); ok {
		t.Fatal("a display-only reset string produced a fictitious time marker")
	}
	for _, reset := range []time.Time{now.Add(7 * time.Hour), now.Add(-time.Hour)} {
		app.Usage.Readings[0].Windows[0].ResetsAt = reset.Unix()
		app.Refresh()
		tt.Frame()
		marker, ok := tt.Find("Time progress 5 hours")
		if !ok || marker.X < track.X || marker.X+marker.W > track.X+track.W {
			t.Fatalf("time marker clips at a period boundary: track=%v marker=%v", track, marker)
		}
	}
}
