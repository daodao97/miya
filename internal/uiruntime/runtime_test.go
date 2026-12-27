package uiruntime

import "testing"

type fakeCompanionWindow struct {
	updates     int
	invalidates int
}

func (w *fakeCompanionWindow) Update(f func()) { w.updates++; f() }
func (w *fakeCompanionWindow) Invalidate()     { w.invalidates++ }
func (w *fakeCompanionWindow) Show()           {}
func (w *fakeCompanionWindow) Focus()          {}
func (w *fakeCompanionWindow) Restore()        {}
func (w *fakeCompanionWindow) IsFocused() bool { return true }
func (w *fakeCompanionWindow) IsMinimized() bool {
	return false
}

func TestAddCompanionWindowFlushesPendingWithoutMainWindow(t *testing.T) {
	oldInline := InlineDispatch.Swap(false)
	t.Cleanup(func() { InlineDispatch.Store(oldInline) })
	SetAppWindow(nil)

	ran := false
	RunOnMain(func() { ran = true })
	if ran {
		t.Fatal("expected callback to queue while no window is open")
	}

	w := &fakeCompanionWindow{}
	remove := AddCompanionWindow(w)
	defer remove()

	if !ran || w.updates != 1 {
		t.Fatalf("expected queued work to flush to companion window: ran=%v updates=%d", ran, w.updates)
	}
}
