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
