package widgets

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
	"miya/internal/textutil"
)

func (task CollaborationTaskView) availability() string {
	return textutil.FirstNonEmpty(task.Result.Availability, task.Availability)
}

func (task CollaborationTaskView) stateLabel() string {
	switch {
	case task.State == dg.Completed && task.availability() == dg.ResultUnavailable:
		return tr("No report received")
	case task.availability() == dg.ResultExpired:
		return tr("The saved result has expired")
	case task.WaitCause == "approval_or_input" && task.State == dg.Running:
		return tr("Awaiting confirmation")
	}
	return collaborationStateLabel(task.State)
}

func (task CollaborationTaskView) excerpt() string {
	if dg.Terminal(task.State) {
		if task.State == dg.Completed && task.availability() == dg.ResultAvailable {
			return task.ResultSummary
		}
		return ""
	}
	return task.Progress
}

func (p *CollaborationPanel) selectTask(id string, v CollaborationPanelView) {
	if v.Connected {
		p.Read(id, v.Call)
	} else {
		p.Selected = id
		p.bump()
	}
}

// The first page is newest first. A newer attempt supersedes its ancestors,
// even if the new attempt has no text. Never show an incoming assignment as
// the result of a task delegated from this conversation.
func (p *CollaborationPanel) receivingTask(botChat bool) CollaborationTaskView {
	if !p.paused && !botChat {
		return CollaborationTaskView{}
	}
	previous := map[string]bool{}
	for _, task := range p.Rows {
		if task.From != p.From || task.ID == "" {
			continue
		}
		if task.PreviousTaskID != "" {
			previous[task.PreviousTaskID] = true
		}
		if previous[task.ID] {
			continue
		}
		if !dg.Terminal(task.State) {
			if task.WaitCause == "approval_or_input" || task.State == dg.NeedsAttention {
				return task
			}
			continue
		}
		if task.availability() == dg.ResultExpired || !task.AcceptedAt.IsZero() || task.Notification == string(dg.NotifyDelivered) {
			break
		}
		if p.paused || task.Notification == string(dg.NotifyExpired) || task.Notification == string(dg.NotifyPending) || task.Notification == string(dg.NotifyNeedsAttention) || task.availability() == dg.ResultUnavailable {
			return task
		}
		break
	}
	return CollaborationTaskView{}
}

func (p *CollaborationPanel) showPaused(botChat bool) bool {
	return p.paused && (botChat || len(p.Rows) > 0)
}

func (p *CollaborationPanel) live(botChat bool) bool {
	p.sigRev().Get()
	if p.Pending != nil || p.Open || p.showPaused(botChat) {
		return true
	}
	return slices.ContainsFunc(p.Rows, collaborationTaskLive)
}

func (p *CollaborationPanel) Visible(v CollaborationPanelView) bool {
	// Keep the list reachable after the owner resumes. Reading a cancelled
	// or expired notification's saved report must not depend on new work.
	return p.live(v.BotChat) || v.BotChat && len(p.Rows) > 0
}

// The notice lives directly above the composer. Opening it reads exactly one
// task, without accepting the result, resuming delivery or starting a turn.
func (p *CollaborationPanel) drawReceiving(v CollaborationPanelView) {
	liveState := ui.NewMemo(v.contentState)
	ui.Dynamic(func() {
		_ = p.sigRev().Get()
		st := liveState.Get()
		if st.from != "" && st.from != p.From {
			return
		}
		task := p.receivingTask(st.botChat)
		showPaused := p.showPaused(st.botChat)
		if !showPaused && task.ID == "" {
			return
		}
		cur := ui.Untrack(v.current)
		pal := cur.Palette
		ui.Column().Key("receiving").Style(s.Width(s.Fill), s.MinWidth(0), s.Radius(12), s.Padding(0, 10), s.Background(pal.Muted.Alpha(0.08))).Children(func() {
			if showPaused {
				locked := st.locked(p)
				ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
					Icon("player-pause", 14, pal.Muted)
					ui.Text(tr("Auto-receive paused")).Style(s.FontSize(12), s.TextColor(pal.Muted), s.Grow(1), s.MinWidth(0))
					label := tr("Resume receiving results")
					resume := ui.ButtonBase().Key("resume-receiving").Label(label).Disabled(locked).Style(s.MinHeight(44), s.Padding(0, 4), s.Radius(8))
					resume.Children(func() {
						ui.Text(label).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(LinkInk))
					})
					resume.OnClick(func() { p.Submit("resume", nil, cur.Call) })
				})
			}
			if task.ID == "" {
				return
			}
			label, status := tr("View details"), task.stateLabel()
			if task.State == dg.Completed && task.availability() == dg.ResultAvailable {
				label = tr("View result")
				status = tr("Saved result")
				if task.Notification == string(dg.NotifyExpired) {
					status = tr("Result notification expired")
				}
			}
			show := ui.ButtonBase().Key("view:"+task.ID).Label(label).Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(44), s.Padding(4, 4), s.Radius(8))
			show.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(status+" · "+msgfmt.NativeText(task.Title)).Style(s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(pal.Ink), s.FontSize(12), s.FontWeight(500))
						if excerpt := strings.Join(strings.Fields(task.excerpt()), " "); excerpt != "" {
							ui.Text(msgfmt.NativeText(excerpt)).Style(s.Width(s.Fill), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(pal.Muted), s.FontSize(12))
						}
					})
					ui.Text(label).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(LinkInk))
					Icon("chevron-right", 12, pal.Muted)
				})
			})
			show.OnClick(func() {
				p.selectTask(task.ID, cur)
				p.SetOpen(true)
			})
		})
	})
}
