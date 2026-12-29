package desktopui

import (
	"encoding/json"
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/widgets"
)

func (app *App) CollaborationCall(request appmodel.CollaborationRequest, done func(json.RawMessage, error)) {
	c := app.C
	if c.State().Remote != nil {
		client, source := c.State().Remote, c.State().ReferenceSource
		go func() {
			var raw json.RawMessage
			err := client.Call("collaboration", request, &raw)
			c.Dispatch(func() {
				if c.State().ReferenceSource != source {
					done(nil, errors.New(tr("The connected workspace changed; retry from the original workspace")))
					return
				}
				done(raw, err)
			})
		}()
		return
	}
	finish := func(value any, err error) {
		var raw json.RawMessage
		if err == nil {
			raw, err = json.Marshal(value)
		}
		done(raw, err)
	}
	value, err := c.CollaborationUserOp(request)
	if work, ok := value.(async.Reply); ok && err == nil {
		go func() { value, err := work(); c.Dispatch(func() { finish(value, err) }) }()
		return
	}
	finish(value, err)
}

func (app *App) CollaborationPane(t model.Thread) (*widgets.CollaborationPanel, widgets.CollaborationPanelView, bool) {
	capability := app.C.CollaborationCapabilities()
	if capability == nil || capability.Version < 1 {
		return nil, widgets.CollaborationPanelView{}, false
	}
	from := app.C.ThreadRef(t).URL()
	// Running and completed turns share the same status row and task toggle.
	v := widgets.CollaborationPanelView{Palette: widgets.TaskPalette{Surface: widgets.Panel, Border: widgets.Line, Ink: widgets.Ink, Muted: widgets.Muted}, Capability: capability, From: from, ReadOnly: t.ReadOnly, Connected: true, Call: app.CollaborationCall, OpenThread: app.openCollaborationThread, Trailing: true, ToggleElsewhere: app.TurnStatusVisible(t)}
	_, v.BotChat = app.chatBot()
	return app.Collaborations.Pane(from), v, true
}

func (app *App) collaborationTasks() {
	type tasksKey struct {
		ok   bool
		from string
	}
	ui.DynamicOn(func() tasksKey {
		app.track()
		_, v, ok := app.CollaborationPane(app.C.Current())
		if !ok {
			return tasksKey{}
		}
		return tasksKey{ok: true, from: v.From}
	}, func(k tasksKey) {
		if !k.ok {
			return
		}
		pane, v, ok := app.CollaborationPane(app.C.Current())
		if !ok {
			return
		}
		v.Current = func() widgets.CollaborationPanelView {
			app.track()
			_, live, ok := app.CollaborationPane(app.C.Current())
			if !ok {
				return v
			}
			return live
		}
		pane.Draw(v)
	})
}

// collaborationToggle is the turn status row's accessory on the desktop.
func (app *App) collaborationToggle(_ model.Thread) {
	type toggleKey struct {
		show bool
		from string
	}
	ui.DynamicOn(func() toggleKey {
		app.track()
		pane, v, ok := app.CollaborationPane(app.C.Current())
		if !ok || !v.ToggleElsewhere || !pane.Visible(v) {
			return toggleKey{}
		}
		return toggleKey{show: true, from: v.From}
	}, func(k toggleKey) {
		if !k.show {
			return
		}
		pane, v, ok := app.CollaborationPane(app.C.Current())
		if !ok {
			return
		}
		v.Current = func() widgets.CollaborationPanelView {
			app.track()
			_, live, ok := app.CollaborationPane(app.C.Current())
			if !ok {
				return v
			}
			return live
		}
		ui.Row().Style(s.NoShrink(true), s.Margin(0, -8, 0, 0)).Children(func() { pane.DrawToggle(v) })
	})
}

func (app *App) openCollaborationThread(raw string) {
	ref, ok := model.ParseThreadURL(raw)
	if !ok || ref.Source != app.C.State().ReferenceSource {
		app.Notice = tr("Conversation unavailable")
		return
	}
	target, found := app.resolveThreadByRef(ref)
	if !found {
		app.Notice = tr("Conversation unavailable")
		return
	}
	app.Collaborations.ClosePopovers()

	// When opening a delegated subtask from a parent conversation, place the
	// main conversation on the left (primary) and the subtask on the right
	// (secondary) instead of navigating away from the main context.
	layout := app.ensurePanes()
	parent := app.C.Current()
	if layout.DelegationOwner > 0 {
		if owner := app.C.ThreadWithID(layout.DelegationOwner); owner.ID != 0 {
			parent = owner
		}
	}
	if app.Section == "" && target.IsDelegatedRun() && parent.ID != 0 && target.ID != parent.ID && (!layout.IsMulti() || layout.DelegationOwner == parent.ID) {
		app.undismissDelegatedPane(parent.ID, target.ID)
		app.openDelegatedSubtaskPane(parent, target)
		return
	}
	app.openThreadByRef(ref, tr("Conversation unavailable"), nil)
}

func (app *App) resolveThreadByRef(ref model.ThreadRef) (model.Thread, bool) {
	for _, t := range app.C.AllThreads() {
		if app.C.ThreadRef(t) == ref {
			return t, true
		}
	}
	return model.Thread{}, false
}

func (app *App) resolveThreadURL(raw string) (model.Thread, bool) {
	if raw == "" {
		return model.Thread{}, false
	}
	ref, ok := model.ParseThreadURL(raw)
	if !ok || ref.Source != app.C.State().ReferenceSource {
		return model.Thread{}, false
	}
	return app.resolveThreadByRef(ref)
}

func (app *App) dismissDelegatedPane(parentID, workerID int) {
	if parentID <= 0 || workerID <= 0 {
		return
	}
	if app.dismissedDelegations == nil {
		app.dismissedDelegations = map[int]map[int]bool{}
	}
	if app.dismissedDelegations[parentID] == nil {
		app.dismissedDelegations[parentID] = map[int]bool{}
	}
	app.dismissedDelegations[parentID][workerID] = true
}

func (app *App) undismissDelegatedPane(parentID, workerID int) {
	if app.dismissedDelegations == nil || app.dismissedDelegations[parentID] == nil {
		return
	}
	delete(app.dismissedDelegations[parentID], workerID)
}

func (app *App) isDelegatedPaneDismissed(parentID, workerID int) bool {
	return app.dismissedDelegations != nil && app.dismissedDelegations[parentID][workerID]
}

// activeDelegationPanes discovers non-terminal delegated subtask threads
// belonging to parent from both timeline cards and the collaboration panel.
func (app *App) activeDelegationPanes(parent model.Thread) []DelegationPaneSpec {
	if parent.ID == 0 || parent.IsDelegatedRun() {
		return nil
	}
	var specs []DelegationPaneSpec
	seen := map[int]bool{parent.ID: true}
	addURL := func(raw string, state dg.State) {
		if raw == "" || dg.Terminal(state) || len(specs) >= maxAutoDelegationSubtask {
			return
		}
		worker, ok := app.resolveThreadURL(raw)
		if !ok || worker.ID == 0 || seen[worker.ID] || app.isDelegatedPaneDismissed(parent.ID, worker.ID) {
			return
		}
		seen[worker.ID] = true
		specs = append(specs, DelegationPaneSpec{
			ThreadID:  worker.ID,
			Workspace: app.C.ThreadWorkspace(worker.ID),
		})
	}
	for _, m := range parent.Messages {
		for _, card := range m.Delegations {
			if card.Read || card.Thread == "" {
				continue
			}
			addURL(card.Thread, dg.State(card.State))
		}
	}
	if from := app.C.ThreadRef(parent).URL(); from != "" {
		if pane := app.Collaborations.Pane(from); pane != nil {
			for _, row := range pane.Rows {
				addURL(row.Thread, row.State)
			}
		}
	}
	return specs
}

// syncDelegationPanes automatically applies the master-detail split layout
// when the focused conversation has active delegated subtasks: main
// conversation stays primary on the left, subtasks stack on the right.
func (app *App) syncDelegationPanes() {
	if app.C == nil || app.Section != "" || app.Mobile {
		return
	}
	if (app.draggingPaneID != nil && app.draggingPaneID.Peek() != 0) ||
		(app.paneResizing != nil && app.paneResizing.Peek()) {
		return
	}
	layout := app.ensurePanes()
	// Respect custom manual multi-pane arrangements created by the user.
	if layout.IsMulti() && layout.DelegationOwner == 0 {
		return
	}

	parent := app.C.Current()
	if layout.DelegationOwner > 0 {
		owner := app.C.ThreadWithID(layout.DelegationOwner)
		if owner.ID == 0 {
			return
		}
		parent = owner
	}
	if parent.ID == 0 || parent.IsDelegatedRun() {
		return
	}

	activeSpecs := app.activeDelegationPanes(parent)
	if len(activeSpecs) == 0 {
		return
	}

	// Preserve existing right-side subtasks already open for this owner (even
	// if one just completed so the user can finish reading it), then append
	// any newly started active subtasks up to the cap.
	var desired []DelegationPaneSpec
	seen := map[int]bool{parent.ID: true}
	if layout.DelegationOwner == parent.ID {
		for _, leaf := range layout.Leaves() {
			if !leaf.Delegated || leaf.ThreadID <= 0 || seen[leaf.ThreadID] {
				continue
			}
			if app.C.ThreadWithID(leaf.ThreadID).ID == 0 {
				continue
			}
			seen[leaf.ThreadID] = true
			desired = append(desired, DelegationPaneSpec{
				ThreadID:  leaf.ThreadID,
				Workspace: leaf.Workspace,
			})
		}
	}
	for _, st := range activeSpecs {
		if seen[st.ThreadID] || len(desired) >= maxAutoDelegationSubtask {
			continue
		}
		seen[st.ThreadID] = true
		desired = append(desired, st)
	}
	if len(desired) == 0 {
		return
	}

	mainWS := app.C.ThreadWorkspace(parent.ID)
	if layout.ApplyDelegationLayout(parent.ID, mainWS, desired) {
		app.bumpPaneTree()
		app.Bump()
	}
}

func (app *App) openDelegatedSubtaskPane(parent, target model.Thread) {
	layout := app.ensurePanes()
	if existing := layout.FindByThread(target.ID); existing != nil {
		app.ActivatePane(existing.ID)
		return
	}
	var desired []DelegationPaneSpec
	seen := map[int]bool{parent.ID: true}
	if layout.DelegationOwner == parent.ID {
		for _, leaf := range layout.Leaves() {
			if !leaf.Delegated || leaf.ThreadID <= 0 || seen[leaf.ThreadID] {
				continue
			}
			seen[leaf.ThreadID] = true
			desired = append(desired, DelegationPaneSpec{
				ThreadID:  leaf.ThreadID,
				Workspace: leaf.Workspace,
			})
		}
	}
	desired = append(desired, DelegationPaneSpec{
		ThreadID:  target.ID,
		Workspace: app.C.ThreadWorkspace(target.ID),
	})
	mainWS := app.C.ThreadWorkspace(parent.ID)
	if layout.ApplyDelegationLayout(parent.ID, mainWS, desired) {
		app.Section = ""
		if sub := layout.FindByThread(target.ID); sub != nil {
			layout.ActiveID = sub.ID
			app.activatePaneLocked(sub)
		}
		app.bumpPaneTree()
		app.Bump()
	}
}
