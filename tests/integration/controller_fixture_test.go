package integration

import (
	"context"
	"sync"
	"testing"
	"time"

	codex "miya/internal/agent/codex/native"
	"miya/internal/appmodel"
	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/controller"
	projectmodel "miya/internal/project/model"
	"miya/internal/uiruntime"
)

// Test fixtures shared by every platform's tests.

// testDispatch is a controller's own queue of dispatched work, so that a
// run still ending after its test never touches the shared dispatch state.
type testDispatch struct {
	mu sync.Mutex
	q  []func()
}

func (d *testDispatch) push(f func()) { d.mu.Lock(); d.q = append(d.q, f); d.mu.Unlock() }

func (d *testDispatch) take() []func() {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := d.q
	d.q = nil
	return q
}

// drain runs what is dispatched, and what that dispatches, on the test.
func (d *testDispatch) drain() {
	for q := d.take(); len(q) > 0; q = d.take() {
		for _, f := range q {
			f()
		}
	}
}

// The headless service and the UI normally live in different processes.
// The in-process fixture uses the service executor and invalidation hook,
// without touching the test window's global MyGo dependency tracker.
func serverValue[T any](value T) (func() T, func(T)) {
	return func() T { return value }, func(next T) { value = next; uiruntime.Invalidate() }
}

// serverController is a controller with every signal the service reads.
func serverController(dir, claudeBin string) *controller.Controller {
	c := &controller.Controller{WindowState: appmodel.WindowState{ReferenceSource: testReferenceSource, Cwd: dir, Ctx: context.Background(), ProjectCache: map[string][]model.Thread{}}, ClaudeBinary: claudeBin}
	c.Agent, c.SetAgent = serverValue(appmodel.AgentCodex)
	c.DraftPermission, c.SetDraftPermission = serverValue("")
	c.Projects, c.SetProjects = serverValue([]projectmodel.Project{{Name: "demo", Path: dir}})
	c.Threads, c.SetThreads = serverValue([]model.Thread{})
	c.Bots, c.SetBots = serverValue([]bot.View{})
	c.Active, c.SetActive = serverValue(0)
	c.Draft, c.SetDraft = serverValue("")
	c.Model, c.SetModel = serverValue("")
	c.Effort, c.SetEffort = serverValue("")
	c.PermissionPolicy, c.SetPermissionPolicy = serverValue("on-request")
	c.Locale, c.SetLocale = serverValue("en")
	c.Models, c.SetModels = serverValue([]codex.Model{})
	c.Attachments, c.SetAttachments = serverValue([]string{})
	c.Status, c.SetStatus = serverValue("")
	c.Ready, c.SetReady = serverValue(false)
	c.Approvals, c.SetApprovals = serverValue([]codex.Approval{})
	c.HistoryStatus, c.SetHistoryStatus = serverValue("")
	c.Revision, c.SetRevision = serverValue(0)
	return c
}

func waitCodexResume(t *testing.T, c *controller.Controller, d *testDispatch, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		d.drain()
		if done() {
			return
		}
	}
	t.Fatalf("Codex fixture timed out: status %q, threads %+v", c.Status(), c.Threads())
}
