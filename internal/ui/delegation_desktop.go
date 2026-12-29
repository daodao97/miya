package desktopui

import (
	"encoding/json"
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/async"
	"miya/internal/chat/model"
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
	app.openThreadByRef(ref, tr("Conversation unavailable"), app.Collaborations.ClosePopovers)
}
