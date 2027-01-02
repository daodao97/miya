package mobile

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func TestMobileBottomSheetUsesNativeSheetAndDismissesOnEscape(t *testing.T) {
	m := composerApp(t)
	m.State.Projects = []model.ProjectSnapshot{
		{Name: "miya", Path: "/repo/miya"},
		{Name: "subapi", Path: "/repo/subapi"},
	}
	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	tt.Frame()

	m.projectPickerOpen = true
	m.Refresh()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	if !tt.HasText("subapi") {
		t.Fatalf("expected project picker sheet to show projects, got %v", tt.Texts())
	}
	if _, ok := tt.Find(tr("Dismiss sheet")); !ok {
		t.Fatal("expected native grabber handle on bottom sheet")
	}

	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	tt.Frame()
	if m.projectPickerOpen {
		t.Fatal("expected Escape to dismiss mobileBottomSheet")
	}
}

func TestMobileConfirmNativeAlertHook(t *testing.T) {
	m := composerApp(t)
	var gotTitle, gotConfirm string
	var gotDestructive bool
	var runConfirm func()
	m.confirmPrompt = func(title, _ string, confirmLabel string, destructive bool, onConfirm func()) {
		gotTitle = title
		gotConfirm = confirmLabel
		gotDestructive = destructive
		runConfirm = onConfirm
	}

	confirmed := false
	handled := m.confirmNativeAlert("Remove desktop", "MacBook Pro", "Remove", true, func() {
		confirmed = true
	})
	if !handled || confirmed || !gotDestructive || gotTitle != "Remove desktop" || gotConfirm != "Remove" || runConfirm == nil {
		t.Fatalf("unexpected confirmNativeAlert state: handled=%v confirmed=%v destructive=%v title=%q confirm=%q", handled, confirmed, gotDestructive, gotTitle, gotConfirm)
	}
	runConfirm()
	if !confirmed {
		t.Fatal("expected confirmed callback to run")
	}
}
