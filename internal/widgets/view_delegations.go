package widgets

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
	"miya/internal/textutil"
)

type CollaborationPanelView struct {
	Palette             TaskPalette
	Capability          *model.CollaborationStatus
	From                string
	ReadOnly, Connected bool
	BotChat             bool
	// trailing aligns the toggle to the right edge instead of filling the row.
	Trailing bool
	// toggleElsewhere omits the toggle because the caller draws it with
	// drawToggle, as both surfaces do in the turn status row.
	ToggleElsewhere bool
	CompactToggle   bool
	Call            collaborationCall
	OpenThread      func(string)
	// Current, when set, returns the live view state so a mounted Draw or
	// DrawToggle reads updated connection, capability, and layout flags
	// without tearing down and remounting its popover.
	Current func() CollaborationPanelView
}

func (v CollaborationPanelView) current() CollaborationPanelView {
	if v.Current != nil {
		return v.Current()
	}
	return v
}

// The desktop and phone render this same task card and action state machine.
func (p *CollaborationPanel) Draw(v CollaborationPanelView) {
	c := ui.Current()
	if v.Capability == nil || v.Capability.Version < 1 {
		return
	}
	var cancel func()
	var seq uint64
	var schedule func(time.Duration)
	schedule = func(d time.Duration) {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		cur := ui.Untrack(v.current)
		if !cur.Connected || p.From == "" {
			return
		}
		seq++
		mySeq := seq
		cancel = c.After(d, func() {
			if seq != mySeq {
				return
			}
			cancel = nil
			cur := ui.Untrack(v.current)
			if !cur.Connected || p.From == "" {
				return
			}
			p.Refresh(cur.Capability, cur.Call, false)
			if seq == mySeq && !ui.Untrack(p.Hidden) {
				schedule(time.Second)
			}
		})
	}
	ui.OnCleanup(func() {
		seq++
		if cancel != nil {
			cancel()
			cancel = nil
		}
	})
	type refreshState struct {
		connected bool
		capRev    uint64
	}
	state := ui.NewMemo(func() refreshState {
		cur := v.current()
		var rev uint64
		if cur.Capability != nil {
			rev = cur.Capability.Revision
		}
		return refreshState{connected: cur.Connected, capRev: rev}
	})
	connected := false
	ui.Effect(func() {
		_ = p.sigRev().Get()
		_ = p.sigOpen().Get()
		st := state.Get()
		if !st.connected || p.From == "" {
			connected = false
			return
		}
		if !connected {
			// Reconnects can retain the old revision even after an
			// interrupted request. Refresh the saved page once.
			connected = true
			p.LoadedAt = time.Time{}
			schedule(0)
		} else if p.LoadedAt.IsZero() && !p.Loaded {
			schedule(0)
		} else if p.Loaded && st.capRev != p.Revision {
			schedule(0)
		} else if !p.Hidden() {
			schedule(time.Second)
		} else if !p.Loaded {
			schedule(3 * time.Second)
		}
	})
	p.drawReceiving(v)
	ui.Show(func() bool {
		_ = p.sigRev().Get()
		_ = p.sigOpen().Get()
		cur := v.current()
		return p.Visible(cur) && !cur.ToggleElsewhere
	}, func() {
		// It fades in as a task starts, and away once none needs the person.
		ui.Row().Key("collaboration").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Align(s.Center), CrossFade).Children(func() {
			if v.Trailing {
				ui.Box().Style(s.Grow(1), s.MinWidth(0))
			}
			p.DrawToggle(v)
		})
	})
}

type collaborationContentState struct {
	from         string
	botChat      bool
	connected    bool
	readOnly     bool
	stale        bool
	storageError string
	opsKey       string
}

// Only these fields affect the controls. A streaming chat update should
// not rebuild the result, popover or buttons underneath a tap.
func (v CollaborationPanelView) contentState() collaborationContentState {
	cur := v.current()
	st := collaborationContentState{
		from: cur.From, botChat: cur.BotChat, connected: cur.Connected, readOnly: cur.ReadOnly,
	}
	if cur.Capability != nil {
		st.stale = cur.Capability.Stale
		st.storageError = cur.Capability.StorageError
		st.opsKey = strings.Join(cur.Capability.Operations, ",")
	} else {
		st.stale = true
	}
	return st
}

func (st collaborationContentState) locked(p *CollaborationPanel) bool {
	return !st.connected || st.readOnly || st.stale || st.storageError != "" || p.storageError != "" || p.Pending != nil || p.Busy
}

func (p *CollaborationPanel) drawContent(v CollaborationPanelView) {
	pals := v.Palette
	liveState := ui.NewMemo(v.contentState)
	makeButton := func(id, label string, disabled any, action func()) {
		b := ui.ButtonBase().Key(id).Style(s.MinHeight(44), s.Padding(6, 9), s.Radius(8)).Label(label)
		switch d := disabled.(type) {
		case bool:
			b.Disabled(d)
		case func() bool:
			b.Disabled(d)
		}
		b.Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.TextColor(pals.Ink))
		})
		b.OnClick(func() {
			action()
		})
	}
	button := func(id, label string, disabled bool, action func()) {
		makeButton(id, label, disabled, action)
	}
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
		ui.Dynamic(func() {
			_ = p.sigRev().Get()
			st := liveState.Get()
			cur := ui.Untrack(v.current)
			locked := st.locked(p)
			if !st.connected {
				ui.Text(tr("Offline · Showing saved task data")).Style(s.FontSize(12), s.TextColor(pals.Muted))
			}
			if p.storageError != "" || st.storageError != "" {
				ui.Text(tr("Task storage unavailable: ")+textutil.FirstNonEmpty(p.storageError, st.storageError)).Style(s.FontSize(12), s.TextColor(Danger), s.Width(s.Fill))
			}
			if p.paused {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4), s.Align(s.Center)).Children(func() {
					ui.Text(tr("Receiving results is paused")).Style(s.FontSize(12), s.TextColor(pals.Muted))
					button("resume", tr("Resume receiving results"), locked, func() { p.Submit("resume", nil, cur.Call) })
				})
			} else if cur.Capability != nil && slices.Contains(cur.Capability.Operations, "pause") {
				button("pause", tr("Pause receiving results"), locked, func() { p.Submit("pause", nil, cur.Call) })
			}
			if p.Err != "" {
				ui.Text(p.Err).Style(s.FontSize(12), s.TextColor(Danger), s.Width(s.Fill)).Selectable()
			}
			if p.Pending != nil {
				if p.Busy {
					ui.Text(tr("Submitting task request…")).Style(s.FontSize(12), s.TextColor(pals.Muted))
				} else {
					button("retry-request", tr("Retry the same request"), !st.connected, func() { p.Retry(cur.Call) })
				}
			}
		})
		// A task's detail and the list cross over only when the selection
		// changes, not on background task refreshes.
		ui.DynamicOn(func() string {
			_ = p.sigRev().Get()
			return p.Selected
		}, func(selected string) {
			if selected != "" {
				ui.Column().Key("detail:"+selected).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), CrossFade).Children(func() {
					ui.Dynamic(func() {
						_ = p.sigRev().Get()
						st := liveState.Get()
						cur := ui.Untrack(v.current)
						locked := st.locked(p)
						p.drawDetail(cur, locked, button)
					})
				})
				return
			}
			ui.Column().Key("tasks").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), CrossFade).Children(func() {
				ui.Dynamic(func() {
					_ = p.sigRev().Get()
					st := liveState.Get()
					cur := ui.Untrack(v.current)
					locked := st.locked(p)
					p.drawTasks(cur, locked, button, makeButton)
				})
			})
		})
	})
}

// drawTasks is the panel's list of tasks, with its actions.
func (p *CollaborationPanel) drawTasks(v CollaborationPanelView, locked bool, button collaborationButton, makeButton func(string, string, any, func())) {
	pals := v.Palette
	if p.Loaded && len(p.Rows) == 0 {
		ui.Text(tr("No collaboration tasks yet")).Style(s.FontSize(12), s.TextColor(pals.Muted))
	}
	ui.ScrollView().Key("task-cards").Style(s.Width(s.Fill), s.MaxHeight(218)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
			for _, task := range p.Rows {
				b := ui.ButtonBase().Key(task.ID).Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(9), s.Radius(9), s.BorderWidth(1), s.BorderColor(pals.Border)).Label(task.Title)
				b.Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.Text(msgfmt.NativeText(task.Title)).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pals.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
						ui.Text(model.AgentName(task.Agent)+" · "+task.stateLabel()).Style(s.FontSize(11), s.TextColor(pals.Muted))
						if text := task.excerpt(); text != "" {
							ui.Text(msgfmt.NativeText(text)).Style(s.FontSize(12), s.TextColor(pals.Muted), s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"))
						}
						if notice := task.notificationLabel(); notice != "" {
							ui.Text(notice).Style(s.FontSize(11), s.TextColor(pals.Muted))
						}
					})
				})
				b.OnClick(func() {
					p.selectTask(task.ID, v)
				})
			}
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
		if p.next != "" {
			makeButton("more", tr("Load more"), func() bool { return p.sigLoading().Get() || !v.Connected }, func() {
				cur := ui.Untrack(v.current)
				p.Refresh(cur.Capability, cur.Call, true)
			})
		}
		active := false
		for _, task := range p.Rows {
			if !dg.Terminal(task.State) {
				active = true
				break
			}
		}
		if active {
			button("cancel-all", tr("Stop all delegated tasks"), locked, func() { p.Submit("cancel_all", nil, v.Call) })
		}
		makeButton("refresh", tr("Refresh"), func() bool { return !v.Connected || p.sigLoading().Get() }, func() {
			cur := ui.Untrack(v.current)
			p.Loaded = false
			p.LoadedAt = time.Time{}
			p.Refresh(cur.Capability, cur.Call, false)
		})
	})
}

func (task CollaborationTaskView) notificationLabel() string {
	// List rows omit the full result, detail responses include it.
	availability := task.availability()
	if dg.Terminal(task.State) && (task.State != dg.Completed || availability == dg.ResultUnavailable) {
		switch dg.NotifyState(task.Notification) {
		case dg.NotifyDelivered:
			return tr("Execution status returned")
		case dg.NotifyPending, dg.NotifySubmitting:
			return tr("Execution status pending delivery")
		}
	}
	if dg.NotifyState(task.Notification).ResultReady(task.State, availability, !task.AcceptedAt.IsZero()) {
		return tr("Result ready")
	}
	return collaborationNotificationLabel(task.Notification)
}

// Hidden reports whether the panel has nothing that needs the person. The
// entry appears while a delegated task runs or still has something to
// resolve, and goes away once every task has ended and returned its result.
// A request in flight or an open popover keeps it visible.
func (p *CollaborationPanel) Hidden() bool {
	p.sigRev().Get()
	if p.Pending != nil || p.Open || p.paused {
		return false
	}
	return !slices.ContainsFunc(p.Rows, collaborationTaskLive)
}

// collaborationTaskLive reports whether a task still runs, or ended but its
// result is still on its way back or needs attention.
func collaborationTaskLive(task CollaborationTaskView) bool {
	if !dg.Terminal(task.State) {
		return true
	}
	switch task.Notification {
	case "watching", "pending", "submitting", "needsAttention":
		return true
	}
	return false
}

// DrawToggle is the Agent tasks button that opens and closes the panel.
func (p *CollaborationPanel) DrawToggle(v CollaborationPanelView) {
	c := ui.Current()
	pals := v.Palette
	openSig := p.sigOpen()
	ui.Watch(openSig.Get, func(open, _ bool) {
		if p.Open != open {
			p.Open = open
			p.bump()
		}
	})

	b := ui.ButtonBase().Key("toggle").Style(s.MinHeight(36), s.Padding(4, 8), s.Radius(8), s.MinWidth(0)).Label(func() string {
		_ = p.sigRev().Get()
		return p.title()
	})
	if !v.Trailing {
		b.Style(s.Grow(1))
	}
	b.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			Icon("git-branch", 14, pals.Muted)
			label := ui.Text(func() string {
				_ = p.sigRev().Get()
				cur := v.current()
				if cur.CompactToggle {
					return fmt.Sprintf("%d", len(p.Rows))
				}
				return p.title()
			}).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"))
			if v.ToggleElsewhere {
				label.Style(s.FontWeight(400), s.TextColor(pals.Muted))
			} else {
				label.Style(s.TextColor(pals.Ink))
			}
			ui.Show(func() bool {
				return p.sigLoading().Get()
			}, func() {
				ui.Spinner().Style(s.FontSize(12))
			})
		})
	})
	b.OnClick(func() {
		p.SetOpen(!openSig.Peek())
	})
	ui.PopoverBase(b, openSig, func(panel ui.Element) {
		// Bound the whole panel, including task actions, to the space above
		// the status row. Long lists and details scroll inside the overlay.
		width := func() s.Length {
			insets := c.SafeArea().Get()
			root := c.Size().Get()
			return s.Px(min(float32(560), max(float32(120), root.Width-insets.Left-insets.Right-24)))
		}
		maxH := func() s.Length {
			insets := c.SafeArea().Get()
			root := c.Size().Get()
			anchor := b.Bounds()
			above := anchor.Y - insets.Top
			below := root.Height - insets.Bottom - anchor.Y - anchor.H
			h := min(float32(480), max(above, below)-20)
			return s.Px(max(float32(1), h-22))
		}
		panel.Key("task-popover").Label(tr("Agent tasks")).Style(
			s.Width(width),
			s.Padding(10),
			s.Background(pals.Surface),
			s.BorderWidth(1),
			s.BorderColor(pals.Border),
			s.Radius(12),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.16)}),
			PopoverMotion,
		)
		ui.ScrollView().Key("task-popover-scroll").Style(s.Width(s.Fill), s.MaxHeight(maxH)).Children(func() {
			p.drawContent(v)
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 8})
}

type collaborationButton func(string, string, bool, func())

func (p *CollaborationPanel) drawDetail(v CollaborationPanelView, locked bool, button collaborationButton) {
	pals := v.Palette
	button("back", tr("Back to tasks"), false, func() { p.Selected = ""; p.bump() })
	task, ok := p.Details[p.Selected]
	if !ok {
		if p.loadingDetail {
			ui.Text(tr("Loading task…")).Style(s.FontSize(12), s.TextColor(pals.Muted))
		} else {
			for _, row := range p.Rows {
				if row.ID == p.Selected {
					ui.Text(msgfmt.NativeText(row.Title)).Style(s.FontSize(13), s.TextColor(pals.Ink), s.Width(s.Fill))
					ui.Text(msgfmt.NativeText(row.excerpt())).Style(s.FontSize(12), s.TextColor(pals.Muted), s.Width(s.Fill))
					break
				}
			}
		}
		return
	}
	ui.Text(msgfmt.NativeText(task.Title)).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pals.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
	statusLine := model.AgentName(task.Agent) + " · " + task.stateLabel()
	if task.State == dg.Completed && task.availability() == dg.ResultAvailable {
		statusLine += " · " + tr("Agent statement only")
	}
	if !task.AcceptedAt.IsZero() {
		statusLine += " · " + tr("Accepted manually")
	}
	ui.Text(statusLine).Style(s.FontSize(12), s.TextColor(pals.Muted))
	ui.Text(tr("Shared workspace: ")+task.Workspace).Style(s.FontSize(11), s.TextColor(pals.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill)).Tooltip(task.Workspace)
	if task.State == dg.Completed && task.Result.Availability == dg.ResultUnavailable {
		ui.Text(tr("No report received. Execution ended without a result body.")).Style(s.FontSize(12), s.TextColor(WarnInk), s.Width(s.Fill))
	}
	if task.WaitCause == "approval_or_input" && task.State == dg.Running {
		ui.Text(tr("Open the execution chat to answer the pending request.")).Style(s.FontSize(12), s.TextColor(WarnInk), s.Width(s.Fill))
	}
	if p.paused && task.Result.Availability == dg.ResultAvailable {
		ui.Text(tr("Auto-receive is paused in the original chat. You can read and accept this fixed result here without resuming delivery.")).Style(s.FontSize(12), s.TextColor(pals.Muted), s.Width(s.Fill))
	}
	if task.Resolution == dg.ResolutionAbandoned {
		ui.Text(tr("Tracking stopped · Native execution is still unverified")).Style(s.FontSize(12), s.TextColor(pals.Muted), s.Width(s.Fill))
	}
	if task.RecheckError != "" {
		ui.Text(task.RecheckError).Style(s.FontSize(12), s.TextColor(Danger), s.Width(s.Fill))
	}
	if notice := task.notificationLabel(); notice != "" {
		ui.Text(notice).Style(s.FontSize(12), s.TextColor(pals.Muted))
	}
	if task.DeliveryReason != "" {
		ui.Text(task.DeliveryReason).Style(s.FontSize(11), s.TextColor(pals.Muted), s.Width(s.Fill))
	}
	ui.ScrollView().Key("result").Style(s.Width(s.Fill), s.MaxHeight(180)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
			if task.Result.Availability == dg.ResultExpired {
				ui.Text(tr("The saved result has expired")).Style(s.FontSize(12), s.TextColor(pals.Muted))
			}
			text := task.Result.Text
			if text == "" && !dg.Terminal(task.State) {
				text = task.Progress
			}
			if text != "" {
				ui.Text(msgfmt.NativeText(text)).Style(s.FontSize(12), s.TextColor(pals.Ink), s.LineHeight(1.5), s.Width(s.Fill)).Selectable()
			}
			if task.Result.Error != "" {
				ui.Text(task.Result.Error).Style(s.FontSize(12), s.TextColor(Danger), s.Width(s.Fill)).Selectable()
			}
			if task.Result.Truncated {
				ui.Text(tr("Result snapshot truncated · Open the target conversation for the full output")).Style(s.FontSize(11), s.TextColor(pals.Muted), s.Width(s.Fill))
			}
			for _, file := range task.Result.Artifacts {
				ui.Text(file).Style(s.FontSize(11), s.TextColor(pals.Muted), s.Width(s.Fill)).Selectable()
			}
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
		if task.Thread != "" && task.Thread != p.From {
			button("open-target", tr("Open target conversation"), false, func() { p.SetOpen(false); v.OpenThread(task.Thread) })
		}
		if task.From != "" && task.From != p.From {
			button("open-source", tr("Open source conversation"), false, func() { p.SetOpen(false); v.OpenThread(task.From) })
		}
		if !dg.Terminal(task.State) {
			button("cancel", tr("Cancel task"), locked || task.CancelRequested, func() { p.Submit("cancel_task", map[string]any{"task_id": task.ID}, v.Call) })
		}
		if task.Notification == "watching" || task.Notification == "pending" {
			button("unwatch", tr("Keep result only"), locked, func() { p.Submit("unwatch_task", map[string]any{"task_id": task.ID}, v.Call) })
		} else if !dg.Terminal(task.State) && task.Resolution != dg.ResolutionAbandoned {
			button("watch", tr("Return results automatically"), locked, func() { p.Submit("watch_task", map[string]any{"task_id": task.ID}, v.Call) })
		}
		if task.State == dg.NeedsAttention {
			button("recheck", tr("Recheck execution"), locked, func() { p.Submit("resolve_task", map[string]any{"task_id": task.ID, "action": "recheck"}, v.Call) })
			if task.Resolution != dg.ResolutionAbandoned {
				button("abandon", tr("Stop tracking"), locked, func() { p.abandon = task.ID; p.bump() })
			}
		}
		if task.State == dg.Completed && task.Result.Availability == dg.ResultAvailable && slices.Contains(v.Capability.Operations, "review_result") {
			accept := task.AcceptedAt.IsZero()
			label := tr("Accept result")
			if !accept {
				label = tr("Undo acceptance")
			}
			button("review-result", label, locked || p.Busy, func() { p.SubmitReview(task, accept, v.Call) })
		}
		if task.Notification == "needsAttention" && task.DeliveryID != "" && slices.Contains(v.Capability.Operations, "resolve_delivery") {
			button("resolve-delivery", tr("Stop tracking this notification"), locked, func() {
				p.abandon = task.DeliveryID
				p.bump()
			})
		}
	})
	if task.DeliveryID != "" && p.abandon == task.DeliveryID {
		ui.Text(tr("The original notification may already have started. Stop tracking it to allow later results; it will not be sent again.")).Style(s.FontSize(12), s.TextColor(pals.Muted), s.Width(s.Fill))
		button("confirm-delivery-resolution", tr("Allow later results"), locked, func() {
			p.Submit("resolve_delivery", map[string]any{"task_id": task.ID, "delivery_id": task.DeliveryID, "reason": "User stopped tracking this uncertain notification to allow later results"}, v.Call)
		})
	}
	if p.abandon == task.ID {
		reasonSig := p.sigReason()
		ui.TextAreaBase(reasonSig).Placeholder(tr("Record why this execution cannot be verified")).Lines(2, 3).Key("reason").Label(tr("Reason for stopping tracking")).Style(s.Width(s.Fill), s.FontSize(13), s.Padding(8), s.BorderWidth(1), s.BorderColor(pals.Border), s.Radius(8)).Disabled(locked).OnChange(func() {
			p.reason = reasonSig.Peek()
		})
		b := ui.ButtonBase().Key("confirm-abandon").Style(s.MinHeight(36), s.Padding(6, 9), s.Radius(8)).Label(tr("Stop tracking this execution")).Disabled(func() bool {
			return locked || strings.TrimSpace(reasonSig.Get()) == ""
		})
		b.Children(func() {
			ui.Text(tr("Stop tracking this execution")).Style(s.FontSize(12), s.TextColor(pals.Ink))
		})
		b.OnClick(func() {
			p.reason = reasonSig.Peek()
			p.Submit("resolve_task", map[string]any{"task_id": task.ID, "action": "abandon", "reason": p.reason}, v.Call)
		})
	}
}
