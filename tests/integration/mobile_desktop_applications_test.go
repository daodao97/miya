package integration

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control/controltest"
	"miya/internal/mobile"
)

func TestDesktopAppSwitcherScrollDuringStreaming(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			_, wait := unlockUI(t)
			d, token, launches := controltest.Application(t)
			d.Windows = func() ([]desktop.Window, error) {
				var windows []desktop.Window
				for i := 1; i <= 12; i++ {
					windows = append(windows, desktop.Window{ID: uint32(i), PID: 101, App: "Safari", Title: fmt.Sprintf("Window %d", i)})
				}
				return windows, nil
			}
			m := testMobileApp()
			p := liveTestDesktopPage(t, m)
			p.Client, p.Pickable, p.AppsAvailable = controltest.Client(t, d, token), true, true
			m.Router().Push("/desktop")
			tt := ui.NewTester(m.ViewRoot, 390, 844)
			setSafeInsets(tt, safeInsets{Top: 59, Bottom: 34})
			tt.SetDark(theme == "dark")
			tt.Advance(time.Second)
			if err := tt.Click("Open app"); err != nil {
				t.Fatal(err)
			}
			wait(func() bool { return len(p.Apps) == 1 })
			tt.Advance(time.Second)
			get := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatal("missing", label)
				}
				return r
			}
			search, start := get("Search apps"), get("Window 5")
			saveMobileNativeSnapshot(t, tt, "switcher-top-"+theme)
			pt := start.Center()
			tt.FingerDown(pt)
			pt.Y -= 15
			tt.FingerMove(pt)
			for i := 1; i <= 5; i++ {
				pt.Y -= 40
				tt.FingerMove(pt)
				m.Refresh() // The live screen keeps receiving frames during the swipe.
				tt.Frame()
				if got := get("Window 5"); got.Y > start.Y-float32(i*40)+1 {
					t.Fatalf("list lost scroll on frame %d: %v -> %v", i, start, got)
				}
			}
			tt.FingerUp(pt)
			m.Refresh()
			tt.Advance(3 * time.Second)
			if get("Search apps") != search || len(p.Queue) != 0 {
				t.Fatalf("swipe moved the search field or reached the Mac: %v", p.Queue)
			}
			saveMobileNativeSnapshot(t, tt, "switcher-bottom-"+theme)
			notes := get("Open Notes")
			if notes.Y < search.Y+search.H || notes.Y+notes.H > get("Open app").Y {
				t.Fatalf("installed app out of reach after fling: %v", notes)
			}
			tt.FingerDown(notes.Center())
			tt.FingerUp(notes.Center())
			wait(func() bool { return launches.Load() == 1 })
		})
	}
}

func TestDesktopAppSwitcherSearchAndRefresh(t *testing.T) {
	_, wait := unlockUI(t)
	d, token, _ := controltest.Application(t)
	titles := make(chan string, 2)
	titles <- "First tab"
	titles <- "Second tab"
	close(titles)
	d.Windows = func() ([]desktop.Window, error) {
		return []desktop.Window{{ID: 1, PID: 101, App: "Safari", Title: <-titles}}, nil
	}
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Client, p.Pickable, p.AppsAvailable = controltest.Client(t, d, token), true, true
	m.DesktopToggleAppSwitcher(p)
	wait(func() bool { return len(p.Apps) == 1 })
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Advance(time.Second)
	if err := tt.Click("Search apps"); err != nil {
		t.Fatal(err)
	}
	tt.Type("saf")
	m.Refresh()
	tt.Frame()
	tt.Type("ari")
	if p.AppSearch != "safari" || !tt.HasText("First tab") || tt.HasText("Notes") {
		t.Fatalf("search was lost or didn't filter: %q", p.AppSearch)
	}
	tt.Type("x")
	if !tt.HasText("No apps found.") {
		t.Fatal("missing empty search result")
	}
	if err := tt.Click("Close search"); err != nil {
		t.Fatal(err)
	}
	if p.AppSearch != "" || !tt.HasText("Notes") {
		t.Fatal("clearing search did not restore apps")
	}
	if err := tt.Click("Refresh list"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		tt.Frame()
		return tt.HasText("Second tab")
	})
}

func TestDesktopApplicationPickerLaunchesAndShowsWindow(t *testing.T) {
	_, wait := unlockUI(t)
	d, token, calls := controltest.Application(t)
	d.Windows = func() ([]desktop.Window, error) {
		return []desktop.Window{{ID: 5, PID: 9, App: "Notes", BundleID: "com.apple.Notes", Title: "Draft"}}, nil
	}
	jpeg := windowJPEG(t)
	d.CaptureWindow = func(desktop.Window) ([]byte, error) { return jpeg, nil }
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Client, p.Pickable, p.AppsAvailable, p.Phase, p.Sending = controltest.Client(t, d, token), true, true, "live", false
	m.DesktopChooseApps(p)
	wait(func() bool { return p.Phase == "picker" && !p.Busy })
	if len(p.Apps) != 1 || p.Active || p.Image != nil {
		t.Fatal("app list did not replace the live screen")
	}
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	release := d.HoldWork()
	time.AfterFunc(300*time.Millisecond, release)
	if err := tt.Click("Open Notes"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return p.Phase == "live" && p.Active })
	if calls.Load() != 1 || !p.WindowOnly || p.Window.ID != 5 {
		t.Fatal("app did not open its window", calls.Load(), p.Window)
	}
	// Complete the in-flight frame before disposing the test UI dispatcher.
	wait(func() bool { return p.Image != nil })
	p.Cancel()
	if _, err := p.Client.Session(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopLaunchedWindowMatchesBundleAndIdentity(t *testing.T) {
	app := desktop.Application{BundleID: "com.apple.Notes"}
	old := desktop.Window{ID: 1, PID: 2, BundleID: app.BundleID}
	fresh := desktop.Window{ID: 2, PID: 2, BundleID: app.BundleID}
	unrelated := desktop.Window{ID: 3, PID: 4, BundleID: "other", App: "Notes"}
	for _, tc := range []struct {
		name          string
		before, after []desktop.Window
		want          uint32
	}{
		{"new window", []desktop.Window{old}, []desktop.Window{old, fresh, unrelated}, 2},
		{"existing window", []desktop.Window{old}, []desktop.Window{old, unrelated}, 1},
		{"frontmost of multiple", nil, []desktop.Window{old, fresh}, 1},
		{"same name", nil, []desktop.Window{unrelated}, 0},
		{"reused id different pid", []desktop.Window{old, {ID: 2, PID: 9}}, []desktop.Window{old, fresh}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, ok := mobile.LaunchedDesktopWindow(app, tc.before, tc.after)
			if (tc.want != 0) != ok || w.ID != tc.want {
				t.Fatal(w, ok)
			}
		})
	}
	if _, ok := mobile.LaunchedDesktopWindow(desktop.Application{}, nil, []desktop.Window{old}); ok {
		t.Fatal("guessed app identity")
	}
}

func TestDesktopApplicationPickerSearchAndLayout(t *testing.T) {
	for _, width := range []int{320, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := testMobileApp()
			p := liveTestDesktopPage(t, m)
			p.Active, p.Image, p.Pickable, p.AppsAvailable, p.PickerTab = false, nil, true, true, 1
			p.Phase = "picker"
			m.Router().Push("/desktop")
			p.Apps = []desktop.Application{{ID: "/Applications/Notes.app", Name: "Notes"}, {ID: "/Applications/Terminal.app", Name: "Terminal"}, {ID: finderApplicationForTest, Name: "Finder"}, {ID: "/Applications/Long.app", Name: "A long application name"}}
			tt := ui.NewTester(m.ViewRoot, float32(width), 750)
			tt.Frame()
			tt.Frame()
			for _, s := range []string{"Windows", "Apps", "Notes", "Terminal", "Finder"} {
				if !tt.HasText(s) {
					t.Fatal("missing", s)
				}
			}
			if _, ok := tt.Find("Search apps"); !ok {
				t.Fatal("missing Search apps")
			}
			a, _ := tt.Find("Open Notes")
			b, _ := tt.Find("Open Finder")
			if a.Y != b.Y || b.X <= a.X || b.X+b.W > float32(width) {
				t.Fatal("app grid overflows", a, b)
			}
			saveMobileNativeSnapshot(t, tt, fmt.Sprintf("desktop-apps-%d", int(width)))
			p.AppSearch = "terminal"
			m.Refresh()
			tt.Frame()
			if !tt.HasText("Terminal") || tt.HasText("Notes") {
				t.Fatal("search did not filter apps")
			}
			p.AppSearch = "no match"
			m.Refresh()
			tt.Frame()
			if !tt.HasText("No apps found.") {
				t.Fatal("missing empty state")
			}
		})
	}
}

const finderApplicationForTest = "/System/Library/CoreServices/Finder.app"

func TestDesktopApplicationEntryOnlyOnSupportedMenuLease(t *testing.T) {
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Phase, p.Pickable, p.AppsAvailable = "live", true, true
	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Open app") {
		t.Fatal("missing app entry")
	}
	p.Pickable = false
	m.Refresh()
	tt.Frame()
	if tt.HasText("Open app") {
		t.Fatal("authorization view offered app launching")
	}
	p.Pickable, p.AppsAvailable = true, false
	m.Refresh()
	tt.Frame()
	if tt.HasText("Open app") {
		t.Fatal("old host offered app launching")
	}
}

func TestDesktopApplicationLaunchWhenLockedUnlocksAndResumesApp(t *testing.T) {
	_, wait := unlockUI(t)
	d, token, calls := controltest.Application(t)
	locked := true
	displays := []desktop.Display{
		{ID: 1, UUID: "disp-main", Name: "Built-in", Main: true, Width: 1512, Height: 982},
		{ID: 2, UUID: "disp-ext", Name: "External", Width: 2560, Height: 1440},
	}
	d.Displays = func() ([]desktop.Display, error) { return displays, nil }
	d.CaptureDisplay = func(desktop.Display) ([]byte, error) { return windowJPEG(t), nil }
	d.InputDisplay = func(desktop.Display, desktop.Input) error { return nil }
	d.Locked = func() (bool, error) { return locked, nil }
	d.Input = func(in desktop.Input) error {
		if in.Kind == "key" && in.Key == "enter" {
			locked = false
		}
		return nil
	}
	d.Windows = func() ([]desktop.Window, error) {
		return []desktop.Window{{ID: 5, PID: 9, App: "Notes", BundleID: "com.apple.Notes", Title: "Draft"}}, nil
	}
	d.CaptureWindow = func(desktop.Window) ([]byte, error) { return windowJPEG(t), nil }

	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Client, p.Pickable, p.AppsAvailable, p.DisplaysAvailable, p.Displays = controltest.Client(t, d, token), true, true, true, displays
	p.Phase, p.Sending = "live", false
	m.DesktopChooseApps(p)
	wait(func() bool { return p.Phase == "picker" && !p.Busy })

	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Open Notes"); err != nil {
		t.Fatal(err)
	}
	// On a locked multi-display Mac, launching an app must jump straight into
	// the live unlock flow rather than dumping the user on the Desktops tab.
	wait(func() bool { return p.Phase == "live" && p.Active && p.Unlock.Locked })
	if p.PickerTab == 2 && p.Phase == "picker" {
		t.Fatal("dumped user onto Desktops picker tab while locked")
	}
	// Unlocking the Mac must automatically resume opening Notes and show its window.
	p.Unlock.Text = "secret"
	m.DesktopUnlock(p)
	wait(func() bool { return p.Phase == "live" && p.Active && p.WindowOnly && p.Window.ID == 5 })
	if calls.Load() != 1 {
		t.Fatalf("expected Notes to launch once after unlock, got %d", calls.Load())
	}
	wait(func() bool { return p.Image != nil })
	p.Cancel()
}

func TestDesktopApplicationPickerFocusesExistingMultiWindowAppImmediately(t *testing.T) {
	_, wait := unlockUI(t)
	d, token, launchCalls := controltest.Application(t)
	var focused desktop.Window
	d.FocusWindow = func(w desktop.Window) error {
		focused = w
		return nil
	}
	d.Windows = func() ([]desktop.Window, error) {
		return []desktop.Window{
			{ID: 12, PID: 9, App: "Notes", BundleID: "com.apple.Notes", Title: "Front Note"},
			{ID: 5, PID: 9, App: "Notes", BundleID: "com.apple.Notes", Title: "Back Note"},
		}, nil
	}
	d.CaptureWindow = func(desktop.Window) ([]byte, error) { return windowJPEG(t), nil }
	m := testMobileApp()
	p := liveTestDesktopPage(t, m)
	p.Client, p.Pickable, p.AppsAvailable, p.Phase, p.Sending = controltest.Client(t, d, token), true, true, "live", false
	m.DesktopChooseApps(p)
	wait(func() bool { return p.Phase == "picker" && !p.Busy })

	tt := ui.NewTester(m.DesktopPageView, 390, 750)
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Open Notes"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return p.Phase == "live" && p.Active })
	if focused.ID != 12 || !p.WindowOnly || p.Window.ID != 12 {
		t.Fatalf("did not immediately open frontmost existing window: focused=%+v window=%+v", focused, p.Window)
	}
	if launchCalls.Load() != 0 {
		t.Fatalf("expected existing app to focus directly without LaunchApplication, got %d launches", launchCalls.Load())
	}
	wait(func() bool { return p.Image != nil })
	p.Cancel()
}
