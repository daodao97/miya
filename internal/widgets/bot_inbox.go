package widgets

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	dg "miya/internal/delegation"
	"miya/internal/interaction"
	"miya/internal/textutil"
)

// InboxPalette holds semantic tokens for Messages and Work items across
// desktop and mobile surfaces so neither side uses hardcoded hex colors.
type InboxPalette struct {
	Surface     s.Color
	Subtle      s.Color
	Border      s.Color
	ControlLine s.Color
	Sep         s.Color
	Hover       s.Color
	Pressed     s.Color
	Ink         s.Color
	Muted       s.Color
	Faint       s.Color
	Accent      s.Color
	ActionFill  s.Color
	Link        s.Color
	AccentInk   s.Color
	OK          s.Color
	Warn        s.Color
	Danger      s.Color
}

func DesktopInboxPalette() InboxPalette {
	return InboxPalette{
		Surface:     Panel,
		Subtle:      Bubble,
		Border:      Line,
		ControlLine: Border,
		Sep:         Line,
		Hover:       Hover,
		Pressed:     Pressed,
		Ink:         Ink,
		Muted:       Muted,
		Faint:       Faint,
		Accent:      Accent,
		ActionFill:  ActionFill,
		Link:        LinkInk,
		AccentInk:   OnAction,
		OK:          Success,
		Warn:        WarnInk,
		Danger:      Danger,
	}
}

func (p InboxPalette) resolved() InboxPalette {
	if p == (InboxPalette{}) {
		return DesktopInboxPalette()
	}
	return p
}

// InboxView uses the host's read markers. A preview always opens that exact
// conversation, not the bot's (possibly unrelated) current home chat.
type InboxView struct {
	Bots            []bot.View
	Threads         func(string) []model.Thread
	Source          string
	Collaboration   *model.CollaborationStatus
	Waiting, Unread func(model.Thread) bool
	WaitingReason   func(model.Thread) string
	Open            func(model.Thread)
	Start           func(bot.View)
	NewBot          func()
	Palette         InboxPalette
	Mobile          bool
	Dark            bool
	Font            float32
}

type botChat struct {
	bot                          bot.View
	thread                       model.Thread
	home, waiting, unread, ready bool
}

func (v InboxView) chats() []botChat {
	var rows []botChat
	for _, b := range v.Bots {
		found := false
		for _, t := range v.Threads(b.HomePath) {
			if t.ServerID == "" || t.ID == 0 {
				continue
			}
			home := t.ServerID == b.HomeServerID && (b.HomeAgent == "" || model.ThreadAgent(t) == b.HomeAgent) && (b.ProfileID == "" || model.ThreadProfileID(t) == b.ProfileID)
			found = found || home
			idle := !t.Busy && !t.Loading
			rows = append(rows, botChat{
				bot: b, thread: t, home: home, waiting: v.Waiting(t),
				unread: idle && v.Unread(t), ready: idle && v.Collaboration.ResultReady(v.Source, t),
			})
		}
		if !found {
			rows = append(rows, botChat{bot: b, home: true})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.waiting != b.waiting {
			return a.waiting
		}
		if a.unread != b.unread {
			return a.unread
		}
		return a.thread.LastActivityAt > b.thread.LastActivityAt
	})
	return rows
}

func (v InboxView) Messages() {
	p := v.Palette.resolved()
	font := v.Font
	if font <= 0 {
		font = 14
	}
	rows := v.chats()
	if len(rows) == 0 {
		inboxEmptyCard("message-circle", tr("No bots yet"), tr("Create a bot to keep persistent instructions and memory in Markdown and delegate tasks across all registered projects."), font, p, v.Mobile, v.NewBot)
		return
	}
	padX := float32(14)
	avatarSize := float32(36)
	minH := float32(60)
	if v.Mobile {
		padX = 16
		avatarSize = 40
		minH = 64
	}
	sepInset := padX + avatarSize + 12

	inboxCard(p, v.Mobile, func() {
		for i, r := range rows {
			if i > 0 {
				inboxSeparator(sepInset, p.Sep)
			}
			t, b := r.thread, r.bot
			isGroup := len(b.Members) > 0
			title := b.Name
			if isGroup {
				title = tr("Group chat") + " · " + title
			}
			if !r.home {
				title += " · " + textutil.FirstNonEmpty(t.Title, tr("Conversation"))
			}
			fallback := b.Purpose
			if isGroup {
				var names []string
				for _, member := range bot.EligibleRoles(v.Bots, b.HomePath) {
					names = append(names, "@"+member.Name)
				}
				fallback = strings.Join(names, " · ")
			}
			reason := ""
			if r.waiting && v.WaitingReason != nil {
				reason = v.WaitingReason(t)
			}
			detail := msgfmt.ActivityDetail(t, r.waiting, reason)
			if r.ready && !r.waiting && !r.unread {
				// The last reply may still say that the worker is running.
				detail = tr("In Work items")
			}
			if t.Busy && detail == "" {
				detail = tr("Working…")
			}
			if b.Paused && !t.Busy && !r.waiting && !r.ready {
				detail = textutil.FirstNonEmpty(fallback, tr("Paused"))
			}
			detail = textutil.FirstNonEmpty(detail, t.Title, fallback, tr("Open chat"))
			detail = cleanSingleLine(detail)

			key := fmt.Sprintf("message:%s:%d", b.ID, t.ID)
			row := inboxRowButton(key, title, minH, padX, p, v.Mobile).Description(detail)
			row.Children(func() {
				if b.Paused {
					ui.Box().Style(s.Width(avatarSize), s.Height(avatarSize), s.NoShrink(true), s.Radius(avatarSize/2), s.Background(p.Subtle), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						Icon("player-pause", avatarSize*0.46, p.Muted)
					})
				} else {
					BotAvatarViewTone(b, avatarSize, p.Subtle, p.Ink)
				}
				text := p
				if b.Paused && !t.Busy && !r.waiting {
					text.Ink = p.Muted
				}
				if r.unread {
					text.Muted = p.Ink
				}
				inboxLabels(title, detail, font, text, v.Mobile, r.waiting || r.unread, func() {
					switch {
					case r.waiting:
						inboxPill(tr("Waiting for you"), p.Warn, p.Warn.Alpha(0.14), font)
					case t.Busy:
					case r.ready:
						inboxPill(tr("Result ready"), p.Muted, p.Subtle, font)
					case b.Paused && !r.unread:
						inboxPill(tr("Paused"), p.Muted, p.Subtle, font)
					}
				})
				if !r.waiting && t.Busy {
					RunningDot(16, p.Accent).Label(tr("Working…"))
				} else if !r.waiting && r.unread {
					SidebarUnreadDot(v.Dark, title)
				}
				Icon("chevron-right", 14, p.Faint)
			})
			row.OnClick(func() {
				if t.ID == 0 {
					v.Start(b)
				} else {
					v.Open(t)
				}
			})
		}
	})
}

type WorkView struct {
	Source             string
	AutomationRevision uint64
	Capability         *model.CollaborationStatus
	Call               collaborationCall
	Refresh            func()
	OpenRef            func(string)
	OpenAutomation     func(string)
	SaveAsAutomation   func(appmodel.WorkItem)
	OpenGit            func(string)
	OpenArtifact       func(appmodel.WorkArtifact) error
	Open               func(model.Thread)
	Waiting            []model.Thread
	WaitingReason      func(model.Thread) string
	Approvals          []interaction.Request
	ApprovalPending    func(interaction.Request) bool
	ApprovalError      func(interaction.Request) string
	AnswerRequest      func(interaction.Request, interaction.Response)
	Palette            InboxPalette
	Mobile             bool
	Font               float32
}

// WorkFeed belongs to one window and one connection. The on-demand response
// never goes into the project or phone state snapshots.
type WorkFeed struct {
	data              appmodel.WorkInbox
	source            string
	last              time.Time
	loading           bool
	selected, err     string
	followID          string
	followDraft       string
	followReqID       string
	followNote        string
	recheckID         string
	recheckPreset     string
	recheckNote       string
	recheckReqID      string
	confirmDelete     string
	confirmClearGroup int
	attemptsOpen      map[string]bool
	showAllCompleted  bool
	generation        uint64
}

func (f *WorkFeed) Reset() {
	*f = WorkFeed{generation: f.generation + 1}
}

func (f *WorkFeed) Loading() bool {
	return f.loading
}

func (f *WorkFeed) Reload() {
	if !f.loading {
		f.last = time.Time{}
		f.err = ""
	}
}

// WaitingCount reports the number of items currently in the Waiting for you
// group from the latest loaded work inbox snapshot.
func (f *WorkFeed) WaitingCount() int {
	n := 0
	for _, it := range f.data.Items {
		switch {
		case it.TrackedID != "":
			if it.AcceptedAt.IsZero() && it.Kind != string(dg.Completed) && it.BlockReason != "no_report" && it.Waiting {
				n++
			}
		case it.Automation == "" && it.Kind == string(dg.Completed) && it.ResultAvailability == dg.ResultUnavailable:
			// Failed or stopped
		case it.Waiting:
			n++
		}
	}
	return n
}

func workItemKey(it appmodel.WorkItem) string {
	if it.ID != "" {
		return it.ID
	}
	return fmt.Sprintf("auto:%s:%d:%s", it.Automation, it.RunStarted.UnixNano(), it.Kind)
}

func workItemDeletable(it appmodel.WorkItem) bool {
	if it.Automation != "" {
		if it.RunStarted.IsZero() {
			return false
		}
		switch it.Kind {
		case automation.AttentionNeedsUser, automation.AttentionFailed, automation.AttentionPartial, automation.AttentionAcceptance:
			return true
		default:
			return false
		}
	}
	if it.TrackedID != "" {
		return true
	}
	if it.ID != "" {
		st := dg.State(it.Kind)
		return dg.Terminal(st) || st == dg.NeedsAttention
	}
	return false
}

func workItemDeleteTarget(it appmodel.WorkItem) appmodel.WorkItemDeleteTarget {
	if it.TrackedID != "" {
		return appmodel.WorkItemDeleteTarget{TrackedID: it.TrackedID}
	}
	if it.Automation != "" {
		return appmodel.WorkItemDeleteTarget{Automation: it.Automation, RunStarted: it.RunStarted}
	}
	return appmodel.WorkItemDeleteTarget{ID: it.ID}
}

func (f *WorkFeed) deleteWorkItems(v WorkView, targets []appmodel.WorkItemDeleteTarget, deletedKey, note string) {
	if f.loading || len(targets) == 0 {
		return
	}
	f.loading = true
	f.err = ""
	f.followNote = ""
	gen := f.generation
	body := appmodel.WorkItemDelete{Source: v.Source}
	if len(targets) == 1 {
		body.ID = targets[0].ID
		body.TrackedID = targets[0].TrackedID
		body.Automation = targets[0].Automation
		body.RunStarted = targets[0].RunStarted
	} else {
		body.Items = targets
	}
	req := appmodel.CollaborationRequest{
		Operation: "delete_work_item",
		Arguments: CollaborationArgsJSON(body),
	}
	v.Call(req, func(_ json.RawMessage, err error) {
		if gen != f.generation {
			return
		}
		f.loading = false
		if err != nil {
			f.err = err.Error()
		} else {
			f.confirmDelete = ""
			f.confirmClearGroup = 0
			if deletedKey == "" || f.selected == deletedKey {
				f.selected = ""
				f.followID = ""
				f.recheckID = ""
			}
			if note != "" {
				f.followNote = note
			}
			f.last = time.Time{}
		}
		v.Refresh()
	})
}

func (f *WorkFeed) request(v WorkView, review *appmodel.ResultReview) {
	if f.loading {
		return
	}
	f.loading = true
	f.err = ""
	f.followNote = ""
	gen := f.generation
	req := appmodel.CollaborationRequest{Operation: "work_inbox"}
	if review != nil {
		req.Operation = "review_result"
		req.Arguments = CollaborationArgsJSON(review)
	}
	v.Call(req, func(raw json.RawMessage, err error) {
		if gen != f.generation {
			return
		}
		f.loading = false
		f.last = time.Now()
		if err == nil && review == nil {
			var next appmodel.WorkInbox
			if err = json.Unmarshal(raw, &next); err == nil {
				f.data = next
			}
		}
		if err != nil {
			f.err = err.Error()
		} else if review != nil {
			f.last = time.Time{}
		}
		v.Refresh()
	})
}

func (f *WorkFeed) sendFollowUp(v WorkView, it appmodel.WorkItem, message, reqID string) {
	message = strings.TrimSpace(message)
	if f.loading || message == "" || (it.ID == "" && it.Automation == "" && it.TrackedID == "") {
		return
	}
	if reqID == "" {
		reqID = textutil.NewID()
	}
	f.loading = true
	f.err = ""
	f.followNote = ""
	gen := f.generation
	req := appmodel.CollaborationRequest{
		Operation: "follow_up_task",
		Arguments: CollaborationArgsJSON(appmodel.TaskFollowUp{
			Source:     v.Source,
			RequestID:  reqID,
			ID:         it.ID,
			Automation: it.Automation,
			RunStarted: it.RunStarted,
			Message:    message,
		}),
	}
	if it.TrackedID != "" {
		req = appmodel.CollaborationRequest{
			Operation: "ask_tracked_thread",
			Arguments: CollaborationArgsJSON(appmodel.TrackThreadAsk{
				Source:    v.Source,
				RequestID: reqID,
				TrackedID: it.TrackedID,
				Message:   message,
			}),
		}
	}
	v.Call(req, func(_ json.RawMessage, err error) {
		if gen != f.generation {
			return
		}
		f.loading = false
		if err != nil {
			f.err = err.Error()
		} else {
			f.followID = ""
			f.followDraft = ""
			f.followReqID = ""
			f.followNote = tr("Sent follow-up")
			f.last = time.Time{}
		}
		v.Refresh()
	})
}

func (f *WorkFeed) trackAction(v WorkView, op string, args any, note string) {
	if f.loading {
		return
	}
	f.loading = true
	f.err = ""
	f.followNote = ""
	gen := f.generation
	req := appmodel.CollaborationRequest{
		Operation: op,
		Arguments: CollaborationArgsJSON(args),
	}
	v.Call(req, func(_ json.RawMessage, err error) {
		if gen != f.generation {
			return
		}
		f.loading = false
		if err != nil {
			f.err = err.Error()
		} else {
			if note != "" {
				f.followNote = note
			}
			f.last = time.Time{}
		}
		v.Refresh()
	})
}

func (f *WorkFeed) scheduleRecheck(v WorkView, it appmodel.WorkItem, preset, note string) {
	if f.loading || preset == "" || (it.ID == "" && it.Automation == "" && it.TrackedID == "") {
		return
	}
	if f.recheckReqID == "" {
		f.recheckReqID = textutil.NewID()
	}
	f.loading = true
	f.err = ""
	f.followNote = ""
	gen := f.generation
	taskID := it.ID
	if it.TrackedID != "" {
		taskID = ""
	}
	req := appmodel.CollaborationRequest{
		Operation: "schedule_follow_up",
		Arguments: CollaborationArgsJSON(appmodel.WorkFollowUpSchedule{
			Source:     v.Source,
			RequestID:  f.recheckReqID,
			ID:         taskID,
			TrackedID:  it.TrackedID,
			Automation: it.Automation,
			RunStarted: it.RunStarted,
			Preset:     preset,
			Note:       strings.TrimSpace(note),
		}),
	}
	v.Call(req, func(_ json.RawMessage, err error) {
		if gen != f.generation {
			return
		}
		f.loading = false
		if err != nil {
			f.err = err.Error()
		} else {
			f.recheckID = ""
			f.recheckNote = ""
			f.recheckReqID = ""
			f.followNote = tr("Scheduled later check-in")
			f.last = time.Time{}
		}
		v.Refresh()
	})
}

func (f *WorkFeed) cancelRecheck(v WorkView, deliveryID string) {
	if f.loading || deliveryID == "" {
		return
	}
	f.loading = true
	f.err = ""
	f.followNote = ""
	gen := f.generation
	req := appmodel.CollaborationRequest{
		Operation: "cancel_follow_up",
		Arguments: CollaborationArgsJSON(appmodel.WorkFollowUpCancel{
			Source:     v.Source,
			DeliveryID: deliveryID,
		}),
	}
	v.Call(req, func(_ json.RawMessage, err error) {
		if gen != f.generation {
			return
		}
		f.loading = false
		if err != nil {
			f.err = err.Error()
		} else {
			f.followNote = tr("Cancelled check-in")
			f.last = time.Time{}
		}
		v.Refresh()
	})
}

func (f *WorkFeed) Draw(v WorkView) {
	p := v.Palette.resolved()
	font := v.Font
	if font <= 0 {
		font = 14
	}
	if f.source != v.Source {
		f.Reset()
		f.source = v.Source
	}
	cap := v.Capability
	if cap == nil || !slices.Contains(cap.Operations, "work_inbox") {
		inboxEmptyCard("stack-2", tr("Work items"), tr("Update the Miya background service to use Agent tasks"), font, p, v.Mobile, nil)
		return
	}
	TimedView(nil, func(after func(time.Duration)) {
		staleRev := cap.Revision > f.data.Revision || (v.AutomationRevision > 0 && v.AutomationRevision != f.data.AutomationRevision)
		if !f.loading && (time.Since(f.last) > 15*time.Second || (f.err == "" && staleRev && time.Since(f.last) > 250*time.Millisecond)) {
			f.request(v, nil)
		}
		delay := 15 * time.Second
		if staleRev && f.err == "" {
			delay = 300 * time.Millisecond
		}
		if !f.loading {
			after(max(time.Millisecond, delay-time.Since(f.last)))
		}

		sectionGap := float32(18)
		if v.Mobile {
			sectionGap = 20
		}
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(sectionGap)).Children(func() {
			if f.err != "" {
				ui.Row().Key("work-err").Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(8), s.Align(s.Center), s.Radius(10), s.Background(p.Danger.Alpha(0.12)), Reveal).Children(func() {
					Icon("alert-circle", 16, p.Danger)
					ui.Text(f.err).Style(s.FontSize(font-1), s.TextColor(p.Danger), s.Grow(1), s.MinWidth(0)).Selectable()
				})
			}
			if f.followNote != "" {
				ui.Row().Key("work-note").Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(8), s.Align(s.Center), s.Radius(10), s.Background(p.OK.Alpha(0.12)), Reveal).Children(func() {
					Icon("check", 15, p.OK)
					ui.Text(f.followNote).Style(s.FontSize(font-1), s.TextColor(p.OK), s.Grow(1), s.MinWidth(0))
				})
			}

			f.drawAdvisories(v, p, font)

			var groups [4][]appmodel.WorkItem
			targets := map[string]bool{}
			for _, it := range f.data.Items {
				group := 1
				switch {
				case it.TrackedID != "":
					switch {
					case !it.AcceptedAt.IsZero() || it.Kind == string(dg.Completed):
						group = 3
					case it.BlockReason == "no_report":
						group = 2
					case it.Waiting:
						group = 0
					default:
						group = 1
					}
				case it.Automation == "" && it.Kind == string(dg.Completed) && it.ResultAvailability == dg.ResultUnavailable:
					group = 2
				case it.Waiting:
					group = 0
				case it.Kind == string(dg.Failed) || it.Kind == string(dg.Interrupted):
					group = 2
				case it.Kind == string(dg.Completed):
					group = 3
				}
				if it.Waiting && it.Target != "" {
					targets[it.Target] = true
				}
				groups[group] = append(groups[group], it)
			}

			var waitingThreads []model.Thread
			for _, t := range v.Waiting {
				ref := model.ThreadRef{Source: v.Source, Backend: model.ThreadAgent(t), SessionID: t.ServerID, ProfileID: t.ProfileID}
				if !targets[ref.URL()] {
					waitingThreads = append(waitingThreads, t)
				}
			}

			padX := float32(14)
			badgeSize := float32(28)
			minH := float32(54)
			headerPadX := float32(4)
			headerFont := float32(12)
			headerWeight := s.Weight(600)
			if v.Mobile {
				padX = 16
				badgeSize = 30
				minH = 56
				headerPadX = 12
				headerFont = font - 3
				headerWeight = 500
			}
			sepInset := padX + badgeSize + 12

			headings := []string{tr("Waiting for you"), tr("In progress"), tr("Failed or stopped"), tr("Completed")}
			canDeleteOp := slices.Contains(cap.Operations, "delete_work_item")
			totalVisible := 0
			for i, items := range groups {
				count := len(items)
				if i == 0 {
					count += len(waitingThreads)
				}
				if count == 0 {
					continue
				}
				totalVisible += count
				i, items, count := i, items, count
				var clearTargets []appmodel.WorkItemDeleteTarget
				if canDeleteOp && (i == 2 || i == 3) {
					for _, it := range items {
						if workItemDeletable(it) {
							clearTargets = append(clearTargets, workItemDeleteTarget(it))
						}
					}
				}
				ui.Column().Key(fmt.Sprintf("work-section:%d", i)).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), Follow).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(0, headerPadX, 0, headerPadX)).Children(func() {
						ui.Text(headings[i]).Style(s.FontSize(headerFont), s.FontWeight(headerWeight), s.TextColor(p.Muted))
						ui.Row().Style(s.Height(18), s.Padding(0, 6, 0, 6), s.Radius(9), s.Background(p.Subtle), s.Align(s.Center)).Children(func() {
							ui.Text(fmt.Sprintf("%d", count)).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(p.Muted), s.FontFeatures("tnum"))
						})
						if len(clearTargets) > 1 {
							ui.Box().Style(s.Grow(1))
							btnMinH := float32(24)
							btnPadX := float32(8)
							if v.Mobile {
								btnMinH = 36
								btnPadX = 10
							}
							if f.confirmClearGroup == i+1 {
								cancelBtn := ui.ButtonBase().Key(fmt.Sprintf("clear-cancel:%d", i)).Label(tr("Cancel")).Disabled(f.loading).Style(
									s.MinHeight(btnMinH), s.Padding(0, btnPadX), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), HoverColors,
								)
								if !v.Mobile {
									cancelBtn.Style(s.Hover(s.Background(p.Hover)))
								}
								cancelBtn.Children(func() {
									ui.Text(tr("Cancel")).Style(s.FontSize(headerFont), s.FontWeight(500), s.TextColor(p.Muted), s.SingleLine(true))
								})
								cancelBtn.OnClick(func() {
									f.confirmClearGroup = 0
									v.Refresh()
								})
								confirmBtn := ui.ButtonBase().Key(fmt.Sprintf("clear-confirm:%d", i)).Label(tr("Confirm clear")).Disabled(f.loading).Style(
									s.MinHeight(btnMinH), s.Padding(0, btnPadX), s.Radius(7), s.Background(p.Danger.Alpha(0.12)), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), HoverColors,
								)
								confirmBtn.Children(func() {
									ui.Text(tr("Confirm clear")).Style(s.FontSize(headerFont), s.FontWeight(600), s.TextColor(p.Danger), s.SingleLine(true))
								})
								confirmBtn.OnClick(func() {
									f.deleteWorkItems(v, clearTargets, "", fmt.Sprintf(tr("Cleared %d work items"), len(clearTargets)))
								})
							} else {
								clearBtn := ui.ButtonBase().Key(fmt.Sprintf("clear-group:%d", i)).Label(tr("Clear")).Disabled(f.loading).Style(
									s.MinHeight(btnMinH), s.Padding(0, btnPadX), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), HoverColors,
								)
								if !v.Mobile {
									clearBtn.Style(s.Hover(s.Background(p.Hover)))
								}
								clearBtn.Children(func() {
									ui.Text(tr("Clear")).Style(s.FontSize(headerFont), s.FontWeight(500), s.TextColor(p.Muted), s.SingleLine(true))
								})
								clearBtn.OnClick(func() {
									f.confirmClearGroup = i + 1
									f.confirmDelete = ""
									v.Refresh()
								})
							}
						}
					})
					inboxCard(p, v.Mobile, func() {
						rowIdx := 0
						if i == 0 {
							for _, t := range waitingThreads {
								if rowIdx > 0 {
									inboxSeparator(sepInset, p.Sep)
								}
								rowIdx++
								t := t
								title := textutil.FirstNonEmpty(t.Title, tr("Conversation"))
								reason := ""
								if v.WaitingReason != nil {
									reason = v.WaitingReason(t)
								}
								sub := cleanSingleLine(msgfmt.ActivityDetail(t, true, reason))
								row := inboxRowButton(fmt.Sprintf("waiting:%d", t.ID), title, minH, padX, p, v.Mobile)
								row.Children(func() {
									inboxStatusBadge("waiting-chat", true, false, badgeSize, p)
									inboxLabels(title, sub, font, p, v.Mobile, true, func() {
										inboxPill(tr("Waiting for you"), p.Warn, p.Warn.Alpha(0.14), font)
									})
									Icon("chevron-right", 14, p.Faint)
								})
								row.OnClick(func() { v.Open(t) })
								if req, ok := workThreadInlineRequest(v, t); ok {
									f.drawInlineDecision(v, fmt.Sprintf("wait-%d", t.ID), req, sepInset, padX, font, p, func() { v.Open(t) })
								}
							}
						}
						visibleItems := items
						hiddenCompleted := 0
						if i == 3 && !f.showAllCompleted && len(items) > 5 {
							visibleItems = items[:5]
							hiddenCompleted = len(items) - 5
						}
						for _, it := range visibleItems {
							if rowIdx > 0 {
								inboxSeparator(sepInset, p.Sep)
							}
							rowIdx++
							f.task(v, it, p, font, minH, padX, badgeSize, sepInset)
						}
						if hiddenCompleted > 0 {
							inboxSeparator(padX, p.Sep)
							toggle := inboxRowButton("show-more-completed", fmt.Sprintf(tr("Show %d more completed"), hiddenCompleted), 44, padX, p, v.Mobile)
							toggle.Children(func() {
								ui.Text(fmt.Sprintf(tr("Show %d more completed"), hiddenCompleted)).Style(s.FontSize(max(12, font-1)), s.FontWeight(500), s.TextColor(p.Link), TabularNums)
							})
							toggle.OnClick(func() {
								f.showAllCompleted = true
								v.Refresh()
							})
						}
					})
				})
			}

			if f.data.More {
				ui.Text(tr("Showing live tasks first, then recent results (up to 100)")).Style(s.TextColor(p.Muted), s.FontSize(max(11, font-3)), s.Padding(0, headerPadX, 0, headerPadX), s.FontFeatures("tnum"))
			}
			if totalVisible == 0 && f.err == "" {
				if f.loading {
					inboxCard(p, v.Mobile, func() {
						ui.Row().Style(s.Width(s.Fill), s.Padding(36, 24), s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Spinner().Style(s.FontSize(13))
							ui.Text(tr("Loading…")).Style(s.FontSize(font-1), s.TextColor(p.Muted))
						})
					})
				} else {
					inboxEmptyCard("check", tr("No collaboration tasks yet"), "", font, p, v.Mobile, nil)
				}
			}
		})
	})
}

func (f *WorkFeed) task(v WorkView, it appmodel.WorkItem, p InboxPalette, font, minH, padX, badgeSize, sepInset float32) {
	itemKey := workItemKey(it)
	isAuto := it.Automation != ""
	isTracked := it.TrackedID != ""
	selected := f.selected == itemKey
	accepted := !it.AcceptedAt.IsZero()
	missingReport := !isAuto && ((it.Kind == string(dg.Completed) && it.ResultAvailability == dg.ResultUnavailable) || (isTracked && it.BlockReason == "no_report"))
	ready := !isAuto && !isTracked && dg.NotifyState(it.Notification).ResultReady(dg.State(it.Kind), it.ResultAvailability, accepted)
	pausedFixed := !isAuto && !isTracked && it.Kind == string(dg.Completed) && it.ResultAvailability == dg.ResultAvailable && it.ReceivingPaused && it.Notification != string(dg.NotifyDelivered)

	unmetCount := 0
	for _, cr := range it.Criteria {
		if !cr.Met {
			unmetCount++
		}
	}

	stateLabel := collaborationStateLabel(dg.State(it.Kind))
	if isAuto {
		stateLabel = automation.AttentionLabel(it.Kind)
	} else if isTracked {
		switch {
		case accepted:
			stateLabel = tr("Accepted manually")
		case it.TrackPaused:
			stateLabel = tr("Tracking paused")
		case it.BlockReason == "no_report":
			stateLabel = tr("No new reply")
		case it.BlockReason == "expired":
			stateLabel = tr("Expired unmet")
		case it.BlockReason == "check_limit_reached":
			stateLabel = tr("Check limit reached")
		case it.BlockReason == "waiting_user":
			stateLabel = tr("Waiting for you")
		default:
			stateLabel = tr("Tracking")
		}
	} else if missingReport {
		stateLabel = tr("No report received")
	} else if it.Waiting {
		stateLabel = tr("Waiting for you")
	}

	var sub string
	if selected {
		var parts []string
		if it.Owner != "" {
			parts = append(parts, it.Owner)
		}
		if accepted {
			parts = append(parts, tr("Accepted manually")+" · "+automation.FormatTime(it.AcceptedAt))
		} else if stateLabel != "" {
			parts = append(parts, stateLabel)
		}
		if isTracked && unmetCount > 0 && !accepted {
			parts = append(parts, fmt.Sprintf(tr("%d missing"), unmetCount))
		}
		if len(it.Attempts) > 1 {
			parts = append(parts, fmt.Sprintf(tr("%d attempts"), len(it.Attempts)))
		}
		sub = strings.Join(parts, " · ")
	} else {
		var parts []string
		if it.Owner != "" {
			parts = append(parts, it.Owner)
		}
		if isTracked {
			if it.TrackPaused {
				parts = append(parts, tr("Tracking paused"))
			} else if it.BlockReason == "no_report" {
				parts = append(parts, tr("Original chat ended without a new reply"))
			} else if it.BlockReason == "expired" {
				parts = append(parts, tr("Follow-through expired without acceptance"))
			} else if unmetCount > 0 && !accepted {
				parts = append(parts, fmt.Sprintf(tr("%d evidence items missing"), unmetCount))
			} else if excerpt := cleanSingleLine(it.Detail); excerpt != "" {
				parts = append(parts, excerpt)
			}
		} else if missingReport {
			parts = append(parts, tr("Execution finished without a report"))
		} else if pausedFixed {
			parts = append(parts, tr("Auto-receive paused"))
		} else if excerpt := cleanSingleLine(textutil.FirstNonEmpty(it.UserAction, it.Detail)); excerpt != "" {
			parts = append(parts, excerpt)
		}
		sub = strings.Join(parts, " · ")
	}

	title := textutil.FirstNonEmpty(it.Title, tr("Delegated task"))
	badgeKind := it.Kind
	if isAuto {
		badgeKind = "waiting-auto"
	} else if isTracked && it.TrackPaused && !accepted {
		badgeKind = string(dg.Interrupted)
	}
	hasDeleteOp := slices.Contains(v.Capability.Operations, "delete_work_item")
	canDelete := hasDeleteOp && workItemDeletable(it) && (!isTracked || accepted)
	ui.Column().Key("task-wrap:"+itemKey).Style(s.Width(s.Fill), s.MinWidth(0), RowMotion).Children(func() {
		row := inboxRowButton(itemKey, title, minH, padX, p, v.Mobile).Description(sub)
		if !v.Mobile && canDelete {
			row.ContextMenu(func(m *ui.Menu) {
				m.Item(tr("Delete")).OnClick(func() {
					f.selected = itemKey
					f.confirmDelete = itemKey
					f.confirmClearGroup = 0
					f.followID = ""
					f.recheckID = ""
					v.Refresh()
				})
			})
		}
		row.Children(func() {
			inboxStatusBadge(badgeKind, it.Waiting, accepted, badgeSize, p)
			inboxLabels(title, sub, font, p, v.Mobile, it.Waiting, func() {
				switch {
				case isTracked:
					switch {
					case accepted:
						inboxPill(tr("Accepted manually"), p.OK, p.OK.Alpha(0.14), font)
					case it.TrackPaused:
						inboxPill(tr("Tracking paused"), p.Muted, p.Subtle, font)
					case it.Waiting || it.BlockReason == "no_report":
						inboxPill(stateLabel, p.Warn, p.Warn.Alpha(0.14), font)
					default:
						inboxPill(stateLabel, p.Link, p.Accent.Alpha(0.14), font)
					}
				case missingReport:
					inboxPill(tr("No report received"), p.Warn, p.Warn.Alpha(0.14), font)
				case isAuto:
					if stateLabel != "" {
						inboxPill(stateLabel, p.Warn, p.Warn.Alpha(0.14), font)
					}
				case it.Waiting:
					inboxPill(tr("Waiting for you"), p.Warn, p.Warn.Alpha(0.14), font)
				case accepted:
					inboxPill(tr("Accepted manually"), p.OK, p.OK.Alpha(0.14), font)
				case ready:
					inboxPill(tr("Result ready"), p.Muted, p.Subtle, font)
				case it.Kind == string(dg.Failed):
					inboxPill(stateLabel, p.Danger, p.Danger.Alpha(0.12), font)
				case it.Kind == string(dg.Interrupted):
					inboxPill(stateLabel, p.Muted, p.Subtle, font)
				case it.Kind != string(dg.Completed):
					inboxPill(stateLabel, p.Link, p.Accent.Alpha(0.14), font)
				}
			})
			Turn(Icon("chevron-right", 14, p.Faint), selected, 90)
		})
		row.OnClick(func() {
			if f.selected == itemKey {
				f.selected = ""
				if f.followID == itemKey {
					f.followID = ""
				}
				if f.recheckID == itemKey {
					f.recheckID = ""
				}
				if f.confirmDelete == itemKey {
					f.confirmDelete = ""
				}
			} else {
				f.selected = itemKey
				if f.confirmDelete != itemKey {
					f.confirmDelete = ""
				}
			}
			v.Refresh()
		})

		if !selected {
			if it.Waiting {
				if req, ok := workItemInlineRequest(v, it); ok {
					f.drawInlineDecision(v, "item-"+itemKey, req, sepInset, padX, font, p, func() {
						if it.Target != "" && v.OpenRef != nil {
							v.OpenRef(it.Target)
						}
					})
				}
			}
			return
		}
		canReview := it.Reviewable && ((isTracked && slices.Contains(v.Capability.Operations, "accept_tracked_thread")) || (!isTracked && slices.Contains(v.Capability.Operations, "review_result")))
		canFollowUp := (isTracked && slices.Contains(v.Capability.Operations, "ask_tracked_thread") && it.Target != "") ||
			(!isTracked && slices.Contains(v.Capability.Operations, "follow_up_task") && (it.Target != "" || (missingReport && it.From != "")))
		canScheduleFollowUp := slices.Contains(v.Capability.Operations, "schedule_follow_up") && (it.From != "" || (isAuto && it.Target != "") || (isTracked && !accepted))
		canCancelFollowUp := slices.Contains(v.Capability.Operations, "cancel_follow_up")
		canCheckTrack := isTracked && !accepted && slices.Contains(v.Capability.Operations, "check_tracked_thread")
		canPauseTrack := isTracked && !accepted && slices.Contains(v.Capability.Operations, "pause_tracked_thread")
		canCancelTrack := isTracked && slices.Contains(v.Capability.Operations, "cancel_tracked_thread") && (!accepted || !hasDeleteOp)
		canToggleCriterion := isTracked && slices.Contains(v.Capability.Operations, "update_tracked_thread")
		hasActions := it.Target != "" || it.From != "" || isAuto || canReview || canFollowUp || canScheduleFollowUp || canCheckTrack || canPauseTrack || canCancelTrack || canDelete || (it.CanOpenGit && v.OpenGit != nil)
		detailText := strings.TrimSpace(msgfmt.NativeText(it.Detail))
		smallFont := max(11, font-2.5)
		detailPadL := sepInset
		if v.Mobile {
			detailPadL = padX
		}

		ui.Column().Key("task-detail:"+itemKey).Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(6, padX, 14, detailPadL), s.Gap(10), Disclosure).Children(func() {
			// 1. Delivery context line: project, git branch/changes, agent, timestamp.
			var meta []string
			if it.Workspace != "" {
				wsMeta := it.Workspace
				if it.GitBranch != "" {
					wsMeta += " · " + it.GitBranch
				}
				if it.GitChanges > 0 {
					wsMeta += fmt.Sprintf(" · %d %s", it.GitChanges, tr("uncommitted"))
				}
				meta = append(meta, wsMeta)
			}
			if it.Agent != "" {
				meta = append(meta, it.Agent)
			}
			if !it.FinishedAt.IsZero() {
				meta = append(meta, automation.FormatTime(it.FinishedAt))
			} else if !it.CreatedAt.IsZero() {
				meta = append(meta, automation.FormatTime(it.CreatedAt))
			}
			if len(meta) > 0 {
				ui.Text(strings.Join(meta, " · ")).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
			}

			// 2. Explicit status dimensions: result availability, delivery/pause state, verification basis, coverage, manual acceptance.
			if isTracked {
				var trackMeta []string
				if !it.BaselineAt.IsZero() {
					trackMeta = append(trackMeta, tr("Baseline")+" "+automation.FormatTime(it.BaselineAt))
				}
				if it.ResultVersion > 0 {
					trackMeta = append(trackMeta, fmt.Sprintf("v%d", it.ResultVersion))
				}
				if it.MaxChecks > 0 {
					trackMeta = append(trackMeta, fmt.Sprintf(tr("Auto checks %d/%d"), it.CheckCount, it.MaxChecks))
				}
				if !it.ExpiresAt.IsZero() && !accepted {
					trackMeta = append(trackMeta, tr("Expires")+" "+automation.FormatTime(it.ExpiresAt))
				}
				if len(trackMeta) > 0 {
					ui.Text(strings.Join(trackMeta, " · ")).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), TabularNums, s.LineHeight(1.4))
				}
				if it.StaleIgnored {
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Subtle)).Children(func() {
						Icon("clock", 14, p.Muted)
						ui.Text(tr("Earlier replies before the baseline were ignored as stale evidence.")).Style(s.Grow(1), s.MinWidth(0), s.FontSize(smallFont), s.TextColor(p.Muted), s.LineHeight(1.4))
					})
				}
				if it.TrackPaused {
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Subtle)).Children(func() {
						Icon("player-pause", 14, p.Muted)
						ui.Text(tr("Follow-through is paused. Read-only checks and reminders are suspended until you resume.")).Style(s.Grow(1), s.MinWidth(0), s.FontSize(smallFont), s.TextColor(p.Muted), s.LineHeight(1.4))
					})
				}
				if it.BlockReason == "expired" {
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Warn.Alpha(0.12))).Children(func() {
						Icon("clock", 15, p.Warn)
						ui.Text(tr("Follow-through reached its deadline without manual acceptance. Check the conversation, extend, or close it.")).Style(s.Grow(1), s.MinWidth(0), s.FontSize(smallFont), s.TextColor(p.Warn), s.LineHeight(1.4))
					})
				} else if it.BlockReason == "check_limit_reached" {
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Warn.Alpha(0.12))).Children(func() {
						Icon("alert-circle", 15, p.Warn)
						ui.Text(tr("Automatic read-only check limit reached. Run a manual check, ask the original chat, or accept when ready.")).Style(s.Grow(1), s.MinWidth(0), s.FontSize(smallFont), s.TextColor(p.Warn), s.LineHeight(1.4))
					})
				}
				if len(it.Criteria) > 0 {
					ui.Column().Key("criteria:"+itemKey).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
						header := tr("Evidence checklist")
						if unmetCount > 0 && !accepted {
							header += fmt.Sprintf(" · "+tr("%d missing"), unmetCount)
						}
						ui.Text(header).Style(s.FontSize(smallFont), s.FontWeight(500), s.TextColor(p.Muted), TabularNums)
						for _, cr := range it.Criteria {
							cr := cr
							rowH := float32(30)
							if v.Mobile {
								rowH = 44
							}
							btn := ui.ButtonBase().Key("crit:"+itemKey+":"+cr.ID).Label(cr.Label).Disabled(!canToggleCriterion || f.loading).Style(
								s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Width(s.Fill), s.MinHeight(rowH),
								s.Padding(4, 8), s.Radius(8), s.Background(p.Subtle), s.Cursor(s.CursorPointer), HoverColors,
							)
							btn.Children(func() {
								if cr.Met {
									Icon("check", 14, p.OK)
								} else {
									ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true), s.Radius(3.5), s.BorderWidth(1.5), s.BorderColor(p.Muted))
								}
								txt := ui.Text(msgfmt.NativeText(cr.Label)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(smallFont), s.TextColor(p.Ink), s.LineHeight(1.35))
								if cr.Met {
									txt.Style(s.TextColor(p.Muted), s.Strikethrough(true))
								}
							})
							btn.OnClick(func() {
								if !canToggleCriterion {
									return
								}
								f.trackAction(v, "update_tracked_thread", appmodel.TrackThreadUpdate{
									Source:       v.Source,
									TrackedID:    it.TrackedID,
									ToggleItemID: cr.ID,
								}, "")
							})
						}
					})
				}
			}
			if missingReport {
				ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Warn.Alpha(0.12))).Children(func() {
					Icon("alert-circle", 15, p.Warn)
					msg := tr("No report received. Execution ended without a result body; ask the original chat to submit the report.")
					if isTracked {
						msg = tr("Original conversation ended without a new reply after the baseline. Miya did not retry automatically.")
					}
					ui.Text(msg).Style(s.Grow(1), s.MinWidth(0), s.FontSize(smallFont), s.TextColor(p.Warn), s.LineHeight(1.4))
				})
			}
			if pausedFixed {
				ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Subtle)).Children(func() {
					Icon("player-pause", 14, p.Muted)
					ui.Text(tr("Auto-receive is paused in the original chat. You can read and accept this fixed result here without resuming delivery.")).Style(s.Grow(1), s.MinWidth(0), s.FontSize(smallFont), s.TextColor(p.Muted), s.LineHeight(1.4))
				})
			}
			if !isAuto && it.Notification != "" && (!pausedFixed || it.Notification != string(dg.NotifyPending)) {
				row := CollaborationTaskView{State: dg.State(it.Kind), Notification: it.Notification, Availability: it.ResultAvailability, AcceptedAt: it.AcceptedAt}
				if notice := row.notificationLabel(); notice != "" {
					if it.DeliveryReason != "" {
						notice += " · " + it.DeliveryReason
					}
					ui.Text(notice).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), s.LineHeight(1.4))
				}
			}

			// Verification basis & coverage & independent manual acceptance line.
			var statusBits []string
			switch it.VerificationBasis {
			case "check_passed":
				lbl := tr("Configured check passed")
				if it.CheckCommand != "" {
					lbl += " (" + it.CheckCommand + ")"
				}
				statusBits = append(statusBits, lbl)
			case "check_failed":
				lbl := tr("Configured check failed")
				if it.CheckCommand != "" {
					lbl += " (" + it.CheckCommand + ")"
				}
				statusBits = append(statusBits, lbl)
			case "agent_only":
				statusBits = append(statusBits, tr("Agent statement only"))
			}
			if it.Recheck == automation.RecheckPassed {
				statusBits = append(statusBits, tr("Clean-checkout recheck passed"))
			} else if it.Recheck == automation.RecheckFailed {
				statusBits = append(statusBits, tr("Clean-checkout recheck failed"))
			}
			if cov := it.Coverage; cov != nil && cov.Expected > 0 {
				covText := fmt.Sprintf(tr("Coverage %d/%d"), cov.Included, cov.Expected)
				if cov.Partial {
					covText = fmt.Sprintf(tr("Partial coverage %d/%d"), cov.Included, cov.Expected)
					if len(cov.Missing) > 0 {
						covText += " · " + strings.Join(cov.Missing, ", ")
					}
				}
				statusBits = append(statusBits, covText)
			}
			if it.ReportWindow != "" {
				statusBits = append(statusBits, fmt.Sprintf(tr("Window %s"), it.ReportWindow))
			}
			switch it.ReportOutcome {
			case automation.OutcomeUnknown:
				statusBits = append(statusBits, tr("Outcome unknown"))
			case automation.OutcomeDegraded:
				statusBits = append(statusBits, tr("Degraded"))
			case automation.OutcomeRecovered:
				statusBits = append(statusBits, tr("Recovered"))
			}
			if it.UserOutcome == automation.UserOutcomeSucceeded {
				statusBits = append(statusBits, tr("User requests succeeded"))
			} else if it.UserOutcome == automation.UserOutcomeFailed {
				statusBits = append(statusBits, tr("User requests affected"))
			}
			if it.IncidentCount > 1 {
				if !it.IncidentSince.IsZero() {
					statusBits = append(statusBits, fmt.Sprintf(tr("Ongoing %dx since %s"), it.IncidentCount, automation.FormatTime(it.IncidentSince)))
				} else {
					statusBits = append(statusBits, fmt.Sprintf(tr("Ongoing %dx"), it.IncidentCount))
				}
			}
			if accepted {
				statusBits = append(statusBits, tr("Accepted manually")+" · "+automation.FormatTime(it.AcceptedAt))
			} else if it.Reviewable {
				statusBits = append(statusBits, tr("Not accepted manually"))
			}
			if len(statusBits) > 0 {
				ui.Text(strings.Join(statusBits, " · ")).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), s.FontFeatures("tnum"), s.LineHeight(1.45))
			}

			// 3. Result text / user action / findings.
			if it.UserAction != "" {
				ui.Text(msgfmt.NativeText(it.UserAction)).Style(s.Width(s.Fill), s.FontSize(font-1), s.FontWeight(500), s.TextColor(p.Warn), s.LineHeight(1.45))
			}
			if it.ResultFromAttempt != "" && detailText != "" {
				ui.Text(tr("Showing latest effective result from an earlier attempt")).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted))
			}
			if detailText != "" {
				el := ui.Text(detailText).Style(s.Width(s.Fill), s.FontSize(font-1), s.LineHeight(1.48), s.TextColor(p.Ink))
				if !v.Mobile {
					el.Selectable()
				}
			} else if !hasActions && !missingReport {
				ui.Text(stateLabel).Style(s.FontSize(font-2), s.TextColor(p.Muted))
			}
			if len(it.Findings) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(3)).Children(func() {
					for i, finding := range it.Findings {
						ui.Text("• "+msgfmt.NativeText(finding)).Key(fmt.Sprintf("finding:%d", i)).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Ink), s.LineHeight(1.45))
					}
				})
			}

			// 4. Comparable metric deltas (only shown when truly comparable).
			if len(it.Metrics) > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
					for i, m := range it.Metrics {
						ui.Column().Key(fmt.Sprintf("metric:%d", i)).Style(s.Padding(6, 9), s.Gap(2), s.Radius(8), s.Background(p.Subtle)).Children(func() {
							nameLine := m.Name
							if m.Scope != "" {
								nameLine += " · " + m.Scope
							}
							ui.Text(nameLine).Style(s.FontSize(max(10.5, smallFont-0.5)), s.TextColor(p.Muted), s.SingleLine(true))
							ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
								ui.Text(strings.TrimSpace(m.Value)+strings.TrimSpace(m.Unit)).Style(s.FontSize(font-1), s.FontWeight(600), s.TextColor(p.Ink), s.FontFeatures("tnum"), s.SingleLine(true))
								if m.Comparable && m.DeltaText != "" {
									ui.Text(m.DeltaText).Style(s.FontSize(max(10.5, smallFont-0.5)), s.FontWeight(500), s.TextColor(p.Link), s.FontFeatures("tnum"), s.SingleLine(true))
								}
							})
							if !m.Comparable {
								if reason := automation.MetricIncomparableLabel(m.Reason); reason != "" {
									ui.Text(reason).Style(s.FontSize(max(10, smallFont-1)), s.TextColor(p.Muted), s.SingleLine(true))
								}
							}
						})
					}
				})
			}

			if len(it.Refused) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(tr("Blocked by sandbox / approval boundary")).Style(s.FontSize(smallFont), s.FontWeight(500), s.TextColor(p.Warn))
					for _, ref := range it.Refused {
						ui.Text("• "+ref).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), s.MaxLines(2), s.Ellipsis("…"))
					}
				})
			}

			// 5. Deliverables: direct Git diff + validated artifacts with honest live-workspace & drift states.
			if (it.CanOpenGit && v.OpenGit != nil) || len(it.Deliverables) > 0 || len(it.Artifacts) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
					if it.WorkspaceDrifted {
						driftMsg := tr("Workspace changed since this run")
						if it.RunGitCommit != "" && it.CurrentGitCommit != "" && it.RunGitCommit != it.CurrentGitCommit {
							driftMsg += fmt.Sprintf(" (%s → %s)", it.RunGitCommit, it.CurrentGitCommit)
						}
						if accepted {
							driftMsg += " · " + tr("Accepted on an earlier state")
						}
						ui.Row().Key("drift:"+itemKey).Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Warn.Alpha(0.12))).Children(func() {
							Icon("alert-circle", 14, p.Warn)
							ui.Text(driftMsg).Style(s.Grow(1), s.MinWidth(0), s.FontSize(smallFont), s.FontWeight(500), s.TextColor(p.Warn), s.FontFeatures("tnum"), s.LineHeight(1.4))
						})
					} else if it.WorkspaceLiveOnly && (it.CanOpenGit || len(it.Deliverables) > 0) {
						ui.Text(tr("Current workspace · files may have changed since this run")).Style(s.Width(s.Fill), s.FontSize(max(10.5, smallFont-0.5)), s.TextColor(p.Muted))
					}
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
						if it.CanOpenGit && v.OpenGit != nil {
							gitLabel := tr("View Git diff")
							if it.GitChanges > 0 {
								gitLabel = fmt.Sprintf(tr("View Git diff (%d)"), it.GitChanges)
							}
							inboxActionButton("git:"+itemKey, gitLabel, "file-diff", false, false, v.Mobile, font, p, func() {
								v.OpenGit(it.WorkspacePath)
							})
						}
						if len(it.Deliverables) > 0 {
							for i, art := range it.Deliverables {
								art := art
								iconName := artifactIconName(art.Kind)
								if art.Status == "ready" && v.OpenArtifact != nil {
									label := art.Label
									switch art.Drift {
									case "unchanged":
										label += " · " + tr("Unchanged")
									case "modified":
										label += " · " + tr("Modified")
									}
									inboxActionButton(fmt.Sprintf("art:%s:%d", itemKey, i), label, iconName, false, false, v.Mobile, font, p, func() {
										if err := v.OpenArtifact(art); err != nil {
											f.err = err.Error()
											v.Refresh()
										}
									})
								} else {
									statusText := artifactStatusLabel(art.Status)
									label := art.Label
									if statusText != "" {
										label += " · " + statusText
									}
									inboxActionButton(fmt.Sprintf("art-blocked:%s:%d", itemKey, i), label, iconName, false, true, v.Mobile, font, p, func() {})
								}
							}
						} else if len(it.Artifacts) > 0 {
							var names []string
							for _, art := range it.Artifacts {
								if base := filepath.Base(strings.TrimSpace(art)); base != "" && base != "." {
									names = append(names, base)
								}
							}
							if len(names) > 0 {
								ui.Text(tr("Artifacts")+": "+strings.Join(names, ", ")).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
							}
						}
					})
				})
			}

			// 6. Attempt history along previous_task_id chain.
			if len(it.Attempts) > 1 {
				openAttempts := f.attemptsOpen[itemKey]
				attToggle := ui.ButtonBase().Key("attempts-toggle:"+itemKey).Label(fmt.Sprintf(tr("Attempts (%d)"), len(it.Attempts))).Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5), s.Padding(2, 0), s.Cursor(s.CursorPointer),
				)
				attToggle.Children(func() {
					Turn(Icon("chevron-right", 12, p.Muted), openAttempts, 90)
					ui.Text(fmt.Sprintf(tr("Attempt history (%d)"), len(it.Attempts))).Style(s.FontSize(smallFont), s.FontWeight(500), s.TextColor(p.Muted), s.FontFeatures("tnum"))
				})
				attToggle.OnClick(func() {
					if f.attemptsOpen == nil {
						f.attemptsOpen = map[string]bool{}
					}
					f.attemptsOpen[itemKey] = !openAttempts
					v.Refresh()
				})
				if openAttempts {
					ui.Column().Key("attempts-list:"+itemKey).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4), s.Padding(4, 0, 0, 10), Disclosure).Children(func() {
						for idx, att := range it.Attempts {
							attState := collaborationStateLabel(dg.State(att.State))
							if att.State == string(dg.Completed) && att.ResultAvailability == dg.ResultUnavailable {
								attState = tr("No report received")
							}
							line := fmt.Sprintf("#%d · %s", idx+1, attState)
							if !att.FinishedAt.IsZero() {
								line += " · " + automation.FormatTime(att.FinishedAt)
							}
							if !att.AcceptedAt.IsZero() {
								line += " · " + tr("Accepted manually")
							}
							if att.Summary != "" {
								line += " — " + cleanSingleLine(att.Summary)
							}
							ui.Text(line).Key(fmt.Sprintf("att:%d", idx)).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), s.FontFeatures("tnum"), s.MaxLines(2), s.Ellipsis("…"))
						}
					})
				}
			}

			// 7. Scheduled follow-ups ("Check back later") bound to this item.
			if len(it.FollowUps) > 0 {
				ui.Column().Key("rechecks:"+itemKey).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
					for _, fu := range it.FollowUps {
						fu := fu
						ui.Row().Key("fu:"+fu.ID).Style(s.Width(s.Fill), s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(p.Subtle)).Children(func() {
							Icon("clock", 13, p.Muted)
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
								ui.Text(tr("Check back at")+" "+automation.FormatTime(fu.At)).Style(s.FontSize(smallFont), s.FontWeight(500), s.TextColor(p.Ink), s.FontFeatures("tnum"), s.SingleLine(true))
								if fu.Note != "" {
									ui.Text(fu.Note).Style(s.FontSize(max(10.5, smallFont-0.5)), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
								}
							})
							if canCancelFollowUp {
								cb := ui.ButtonBase().Key("fu-cancel:"+fu.ID).Label(tr("Cancel check-in")).Disabled(f.loading).Style(
									s.NoShrink(true), s.Padding(0, 6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
								)
								if v.Mobile {
									cb.Style(s.MinHeight(44))
								} else {
									cb.Style(s.Height(26), s.Radius(6), s.Hover(s.Background(p.Hover)))
								}
								cb.Children(func() {
									ui.Text(tr("Cancel check-in")).Style(s.FontSize(smallFont), s.FontWeight(500), s.TextColor(p.Danger), s.SingleLine(true))
								})
								cb.OnClick(func() {
									f.cancelRecheck(v, fu.ID)
								})
							}
						})
					}
				})
			}

			// 8. Action buttons: primary CTA first, workflow actions grouped,
			// and destructive/lifecycle actions visually separated to prevent misclicks.
			if hasActions {
				hasDestructive := canCancelTrack || canDelete
				renderPrimaryAndWorkflow := func() {
					if canReview && it.AcceptedAt.IsZero() {
						actionLabel := tr("Accept result")
						if isTracked {
							actionLabel = tr("Accept & close")
						}
						inboxActionButton("review:"+itemKey, actionLabel, "check", true, f.loading, v.Mobile, font, p, func() {
							if isTracked {
								f.trackAction(v, "accept_tracked_thread", appmodel.TrackThreadAction{
									Source:    v.Source,
									TrackedID: it.TrackedID,
									Accept:    true,
								}, "")
								return
							}
							f.request(v, &appmodel.ResultReview{
								ID:            it.ID,
								Source:        v.Source,
								Revision:      it.Revision,
								Automation:    it.Automation,
								RunStarted:    it.RunStarted,
								ReportVersion: it.ReportVersion,
								Accept:        true,
							})
						})
					}
					if missingReport && !isTracked && canFollowUp {
						inboxActionButton("request-report:"+itemKey, tr("Request report"), "message-circle", true, f.loading, v.Mobile, font, p, func() {
							f.sendFollowUp(v, it, tr("Please submit the structured report and key findings for this task."), "report-"+it.ID)
						})
					}
					if canFollowUp {
						followOpen := f.followID == itemKey
						label := tr("Request changes")
						if isTracked {
							label = tr("Ask original chat")
						}
						if followOpen {
							label = tr("Cancel")
						}
						inboxActionButton("follow-toggle:"+itemKey, label, "message-circle", false, f.loading, v.Mobile, font, p, func() {
							if followOpen {
								f.followID = ""
								f.followReqID = ""
							} else {
								f.followID = itemKey
								f.followDraft = ""
								f.followReqID = textutil.NewID()
								f.recheckID = ""
								f.confirmDelete = ""
							}
							v.Refresh()
						})
					}
					if canCheckTrack {
						inboxActionButton("track-check:"+itemKey, tr("Check now"), "refresh", false, f.loading, v.Mobile, font, p, func() {
							f.trackAction(v, "check_tracked_thread", appmodel.TrackThreadAction{
								Source:    v.Source,
								TrackedID: it.TrackedID,
							}, tr("Checked original conversation (read-only)"))
						})
					}
					if isAuto && v.OpenAutomation != nil {
						inboxActionButton("open-auto:"+itemKey, tr("Open automation"), "clock", false, false, v.Mobile, font, p, func() {
							v.OpenAutomation(it.Automation)
						})
					}
					if it.Target != "" && v.OpenRef != nil {
						openLabel := tr("Open execution")
						if isTracked {
							openLabel = tr("Original chat")
						}
						inboxActionButton("exec:"+itemKey, openLabel, "arrow-up-right", false, false, v.Mobile, font, p, func() {
							v.OpenRef(it.Target)
						})
					}
					if it.From != "" && v.OpenRef != nil {
						inboxActionButton("origin:"+itemKey, tr("Original chat"), "message-circle", false, false, v.Mobile, font, p, func() {
							v.OpenRef(it.From)
						})
					}
					if canPauseTrack {
						pauseLabel := tr("Pause tracking")
						pauseIcon := "player-pause"
						nextPaused := true
						if it.TrackPaused {
							pauseLabel = tr("Resume tracking")
							pauseIcon = "player-play"
							nextPaused = false
						}
						inboxActionButton("track-pause:"+itemKey, pauseLabel, pauseIcon, false, f.loading, v.Mobile, font, p, func() {
							f.trackAction(v, "pause_tracked_thread", appmodel.TrackThreadAction{
								Source:    v.Source,
								TrackedID: it.TrackedID,
								Paused:    nextPaused,
							}, "")
						})
					}
					if canScheduleFollowUp {
						recheckOpen := f.recheckID == itemKey
						label := tr("Check back later")
						if recheckOpen {
							label = tr("Close")
						}
						inboxActionButton("recheck-toggle:"+itemKey, label, "clock", false, f.loading, v.Mobile, font, p, func() {
							if recheckOpen {
								f.recheckID = ""
								f.recheckReqID = ""
							} else {
								f.recheckID = itemKey
								if f.recheckPreset == "" {
									f.recheckPreset = dg.FollowUpPreset30Min
								}
								f.recheckNote = ""
								f.recheckReqID = textutil.NewID()
								f.followID = ""
								f.confirmDelete = ""
							}
							v.Refresh()
						})
					}
					if canReview && !it.AcceptedAt.IsZero() {
						if !isAuto && v.SaveAsAutomation != nil {
							inboxActionButton("save-auto:"+itemKey, tr("Save as automation…"), "clock", false, f.loading, v.Mobile, font, p, func() {
								v.SaveAsAutomation(it)
							})
						}
						inboxActionButton("review:"+itemKey, tr("Undo acceptance"), "", false, f.loading, v.Mobile, font, p, func() {
							if isTracked {
								f.trackAction(v, "accept_tracked_thread", appmodel.TrackThreadAction{
									Source:    v.Source,
									TrackedID: it.TrackedID,
									Accept:    false,
								}, "")
								return
							}
							f.request(v, &appmodel.ResultReview{
								ID:            it.ID,
								Source:        v.Source,
								Revision:      it.Revision,
								Automation:    it.Automation,
								RunStarted:    it.RunStarted,
								ReportVersion: it.ReportVersion,
								Accept:        false,
							})
						})
					}
				}
				renderDestructive := func() {
					if canCancelTrack {
						inboxActionButton("track-cancel:"+itemKey, tr("Stop tracking"), "x", false, f.loading, v.Mobile, font, p, func() {
							f.trackAction(v, "cancel_tracked_thread", appmodel.TrackThreadAction{
								Source:    v.Source,
								TrackedID: it.TrackedID,
							}, tr("Stopped tracking (original conversation untouched)"))
						})
					}
					if canDelete {
						if f.confirmDelete == itemKey {
							ui.Row().Key("delete-confirm-group:"+itemKey).Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
								inboxDangerActionButton("delete-confirm:"+itemKey, tr("Confirm delete"), "trash-2", true, f.loading, v.Mobile, font, p, func() {
									f.deleteWorkItems(v, []appmodel.WorkItemDeleteTarget{workItemDeleteTarget(it)}, itemKey, tr("Deleted work item"))
								})
								inboxActionButton("delete-cancel:"+itemKey, tr("Cancel"), "", false, f.loading, v.Mobile, font, p, func() {
									f.confirmDelete = ""
									v.Refresh()
								})
							})
						} else {
							inboxDangerActionButton("delete:"+itemKey, tr("Delete"), "trash-2", false, f.loading, v.Mobile, font, p, func() {
								f.confirmDelete = itemKey
								f.confirmClearGroup = 0
								f.followID = ""
								f.recheckID = ""
								v.Refresh()
							})
						}
					}
				}

				if v.Mobile {
					ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(renderPrimaryAndWorkflow)
						if hasDestructive {
							ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center), s.Padding(8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Sep)).Children(renderDestructive)
						}
					})
				} else {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(12)).Children(func() {
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(renderPrimaryAndWorkflow)
						if hasDestructive {
							ui.Row().Style(s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(renderDestructive)
						}
					})
				}
				if canReview {
					ui.Text(tr("Acceptance records your review only; it does not merge, discard, publish, or authorize actions.")).Style(s.Width(s.Fill), s.FontSize(max(10.5, smallFont-0.5)), s.TextColor(p.Muted), s.LineHeight(1.35))
				}
			}

			// Inline follow-up / request changes composer.
			if canFollowUp && f.followID == itemKey {
				draftSig := ui.NewSignal(f.followDraft)
				submit := func() {
					text := strings.TrimSpace(draftSig.Peek())
					if text != "" && !f.loading {
						f.followDraft = text
						f.sendFollowUp(v, it, text, f.followReqID)
					}
				}
				inputH := float32(32)
				if v.Mobile {
					inputH = 44
				}
				ui.Row().Key("follow-row:"+itemKey).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Align(s.Center), Reveal).Children(func() {
					in := ui.TextInput(draftSig).Placeholder(tr("Tell the worker what to adjust or check next…"))
					in.OnChange(func() {
						f.followDraft = draftSig.Peek()
						f.followReqID = textutil.NewID()
					})
					in.OnSubmit(submit)
					in.Key("follow-input:"+itemKey).Label(tr("Request changes")).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(inputH), s.FontSize(font-1)).AutoFocus()
					inboxActionButton("follow-send:"+itemKey, tr("Send"), "arrow-up", true, f.loading, v.Mobile, font, p, submit)
				})
			}

			// Inline "Check back later" scheduler reusing follow_up.
			if canScheduleFollowUp && f.recheckID == itemKey {
				noteSig := ui.NewSignal(f.recheckNote)
				presets := []struct {
					key   string
					label string
				}{
					{dg.FollowUpPreset30Min, tr("30 min")},
					{dg.FollowUpPreset2Hours, tr("2 hours")},
					{dg.FollowUpPresetTomorrowMorning, tr("Tomorrow morning")},
				}
				submitRecheck := func() {
					if !f.loading {
						f.recheckNote = strings.TrimSpace(noteSig.Peek())
						preset := textutil.FirstNonEmpty(f.recheckPreset, dg.FollowUpPreset30Min)
						f.scheduleRecheck(v, it, preset, f.recheckNote)
					}
				}
				inputH := float32(32)
				if v.Mobile {
					inputH = 44
				}
				ui.Column().Key("recheck-box:"+itemKey).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), Reveal).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
						for _, preset := range presets {
							preset := preset
							active := f.recheckPreset == preset.key
							inboxActionButton("preset:"+preset.key+":"+itemKey, preset.label, "", active, f.loading, v.Mobile, font, p, func() {
								f.recheckPreset = preset.key
								f.recheckReqID = textutil.NewID()
								v.Refresh()
							})
						}
					})
					ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Align(s.Center)).Children(func() {
						in := ui.TextInput(noteSig).Placeholder(tr("Optional check-in note…"))
						in.OnChange(func() {
							f.recheckNote = noteSig.Peek()
							f.recheckReqID = textutil.NewID()
						})
						in.OnSubmit(submitRecheck)
						in.Key("recheck-input:"+itemKey).Label(tr("Check-in note")).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(inputH), s.FontSize(font-1))
						inboxActionButton("recheck-save:"+itemKey, tr("Schedule"), "clock", true, f.loading, v.Mobile, font, p, submitRecheck)
					})
				})
			}
		})
	})
}

func workRequestInlineSupported(a interaction.Request) bool {
	if !a.BlocksTurn() {
		return false
	}
	switch a.Kind() {
	case interaction.Questions:
		if len(a.Questions) != 1 {
			return false
		}
		q := a.Questions[0]
		return !q.MultiSelect && !q.IsSecret && len(q.Options) > 0
	case interaction.Approval:
		return strings.TrimSpace(a.Command) != "" || strings.TrimSpace(a.Reason) != "" || strings.TrimSpace(a.Message) != ""
	default:
		return false
	}
}

func workThreadInlineRequest(v WorkView, t model.Thread) (interaction.Request, bool) {
	if v.AnswerRequest == nil || len(v.Approvals) == 0 || t.ServerID == "" {
		return interaction.Request{}, false
	}
	single := []model.Thread{t}
	for _, a := range v.Approvals {
		if !workRequestInlineSupported(a) {
			continue
		}
		if _, ok := appmodel.MatchApprovalThread(single, a); ok {
			return a, true
		}
	}
	return interaction.Request{}, false
}

func workItemInlineRequest(v WorkView, it appmodel.WorkItem) (interaction.Request, bool) {
	if v.AnswerRequest == nil || len(v.Approvals) == 0 || it.Target == "" {
		return interaction.Request{}, false
	}
	ref, ok := model.ParseThreadURL(it.Target)
	if !ok || ref.SessionID == "" {
		return interaction.Request{}, false
	}
	candidate := []model.Thread{{ID: 1, Agent: ref.Backend, ServerID: ref.SessionID, ProfileID: ref.ProfileID}}
	for _, a := range v.Approvals {
		if !workRequestInlineSupported(a) {
			continue
		}
		if _, ok := appmodel.MatchApprovalThread(candidate, a); ok {
			return a, true
		}
	}
	return interaction.Request{}, false
}

func (f *WorkFeed) drawInlineDecision(v WorkView, key string, a interaction.Request, sepInset, padX, font float32, p InboxPalette, openContext func()) {
	pending := v.ApprovalPending != nil && v.ApprovalPending(a)
	errText := ""
	if v.ApprovalError != nil {
		errText = strings.TrimSpace(v.ApprovalError(a))
	}
	smallFont := max(11, font-2)
	detailPadL := sepInset
	if v.Mobile {
		detailPadL = padX
	}
	ui.Column().Key("inline-decision:"+key).Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(2, padX, 12, detailPadL), s.Gap(8), Reveal).Children(func() {
		if errText != "" {
			ui.Text(errText).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Danger), s.LineHeight(1.4))
		}
		switch a.Kind() {
		case interaction.Questions:
			q := a.Questions[0]
			if q.Question != "" {
				ui.Text(q.Question).Style(s.Width(s.Fill), s.FontSize(font-1), s.FontWeight(500), s.TextColor(p.Ink), ProseBody(1.45))
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				for idx, opt := range q.Options {
					opt := opt
					inboxActionButton(fmt.Sprintf("inline-opt:%s:%d", key, idx), opt.Label, "", idx == 0, pending, v.Mobile, font, p, func() {
						v.AnswerRequest(a, interaction.Response{
							Action:  interaction.Submit,
							Answers: map[string]string{q.ID: opt.Label},
						})
					})
				}
				if openContext != nil {
					inboxActionButton("inline-open:"+key, tr("Open conversation"), "arrow-up-right", false, false, v.Mobile, font, p, openContext)
				}
			})
		case interaction.Approval:
			if reason := textutil.FirstNonEmpty(strings.TrimSpace(a.Reason), strings.TrimSpace(a.Message)); reason != "" {
				ui.Text(reason).Style(s.Width(s.Fill), s.FontSize(font-1), s.TextColor(p.Ink), ProseBody(1.45))
			}
			if cmd := strings.TrimSpace(a.Command); cmd != "" {
				ui.Box().Style(s.Width(s.Fill), s.Padding(7, 10), s.Radius(8), s.Background(p.Subtle)).Children(func() {
					ui.Text(cmd).Style(s.Width(s.Fill), s.Font(MonoFont), s.FontSize(smallFont), s.TextColor(p.Ink), s.MaxLines(3), s.Ellipsis("…"))
				})
			}
			if cwd := strings.TrimSpace(a.Cwd); cwd != "" {
				ui.Text(cwd).Style(s.Width(s.Fill), s.FontSize(max(10.5, smallFont-0.5)), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				inboxActionButton("inline-allow:"+key, tr("Allow once"), "check", true, pending, v.Mobile, font, p, func() {
					v.AnswerRequest(a, interaction.Response{Action: interaction.Allow})
				})
				inboxDangerActionButton("inline-deny:"+key, tr("Deny"), "x", false, pending, v.Mobile, font, p, func() {
					v.AnswerRequest(a, interaction.Response{Action: interaction.Decline})
				})
				if openContext != nil {
					inboxActionButton("inline-open:"+key, tr("Open conversation"), "arrow-up-right", false, false, v.Mobile, font, p, openContext)
				}
			})
		}
	})
}

// AutomationDraftPromptFromWorkItem turns an accepted work item into a
// plain-language automation draft request. Callers must keep the resulting
// automation disabled until the person explicitly reviews and saves it.
func AutomationDraftPromptFromWorkItem(it appmodel.WorkItem) string {
	var b strings.Builder
	title := strings.TrimSpace(textutil.FirstNonEmpty(it.Goal, it.Title))
	if title != "" {
		b.WriteString(title)
	}
	if detail := strings.TrimSpace(it.Detail); detail != "" && detail != title {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(tr("Reference outcome: "))
		b.WriteString(detail)
	}
	var paths []string
	for _, art := range it.Deliverables {
		if art.RelPath != "" {
			paths = append(paths, art.RelPath)
		} else if art.Label != "" {
			paths = append(paths, art.Label)
		}
	}
	if len(paths) > 0 {
		b.WriteString("\n\n")
		b.WriteString(tr("Deliverables: "))
		b.WriteString(strings.Join(paths, ", "))
	}
	if it.CheckCommand != "" {
		b.WriteString("\n\n")
		b.WriteString(tr("Verification command: "))
		b.WriteString(it.CheckCommand)
	}
	return strings.TrimSpace(b.String())
}

func (f *WorkFeed) drawAdvisories(v WorkView, p InboxPalette, font float32) {
	if len(f.data.Conflicts) == 0 && len(f.data.StalledCoordinators) == 0 {
		return
	}
	smallFont := max(11, font-2)
	ui.Column().Key("work-advisories").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
		for idx, c := range f.data.Conflicts {
			c := c
			headline := fmt.Sprintf(tr("%d active tasks share workspace %s"), c.Count, textutil.FirstNonEmpty(c.Workspace, c.WorkspacePath))
			var subParts []string
			if len(c.Titles) > 0 {
				subParts = append(subParts, strings.Join(c.Titles, " · "))
			}
			if len(c.OverlappingPaths) > 0 {
				subParts = append(subParts, tr("Overlapping write paths: ")+strings.Join(c.OverlappingPaths, ", "))
			}
			ui.Row().Key(fmt.Sprintf("conflict:%d:%s", idx, c.WorkspacePath)).Style(
				s.Width(s.Fill), s.Padding(10, 14), s.Gap(10), s.Align(s.Center), s.Radius(10),
				s.Background(p.Warn.Alpha(0.11)), s.BorderWidth(1), s.BorderColor(p.Warn.Alpha(0.28)), Reveal,
			).Children(func() {
				Icon("alert-circle", 16, p.Warn)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(headline).Style(s.Width(s.Fill), s.FontSize(font-1), s.FontWeight(600), s.TextColor(p.Warn), s.FontFeatures("tnum"))
					if len(subParts) > 0 {
						ui.Text(strings.Join(subParts, " — ")).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), s.MaxLines(2), s.Ellipsis("…"))
					}
				})
				if c.CanOpenGit && v.OpenGit != nil {
					inboxActionButton(fmt.Sprintf("conflict-git:%d", idx), tr("View Git diff"), "file-diff", false, false, v.Mobile, font, p, func() {
						v.OpenGit(c.WorkspacePath)
					})
				}
			})
		}
		for idx, st := range f.data.StalledCoordinators {
			st := st
			headline := fmt.Sprintf(tr("%d completed results with no follow-up yet"), st.CompletedCount)
			if st.CompletedCount == 1 {
				headline = tr("1 completed result with no follow-up yet")
			}
			if st.Owner != "" {
				headline = st.Owner + " · " + headline
			}
			ui.Row().Key(fmt.Sprintf("stalled:%d:%s", idx, st.ParentRef)).Style(
				s.Width(s.Fill), s.Padding(10, 14), s.Gap(10), s.Align(s.Center), s.Radius(10),
				s.Background(p.Subtle), s.BorderWidth(1), s.BorderColor(p.Border), Reveal,
			).Children(func() {
				Icon("clock", 16, p.Link)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(headline).Style(s.Width(s.Fill), s.FontSize(font-1), s.FontWeight(500), s.TextColor(p.Ink), s.FontFeatures("tnum"))
					if len(st.TaskTitles) > 0 {
						ui.Text(strings.Join(st.TaskTitles, " · ")).Style(s.Width(s.Fill), s.FontSize(smallFont), s.TextColor(p.Muted), s.MaxLines(2), s.Ellipsis("…"))
					}
				})
				if st.ParentRef != "" && v.OpenRef != nil {
					inboxActionButton(fmt.Sprintf("stalled-open:%d", idx), tr("Open conversation"), "arrow-up-right", false, false, v.Mobile, font, p, func() {
						v.OpenRef(st.ParentRef)
					})
				}
			})
		}
	})
}

func artifactIconName(kind string) string {
	switch kind {
	case "image":
		return "photo"
	case "report":
		return "file-text"
	default:
		return "file"
	}
}

func artifactStatusLabel(status string) string {
	switch status {
	case "missing":
		return tr("File missing")
	case "outside":
		return tr("Outside workspace")
	case "unauthorized":
		return tr("Access denied")
	default:
		return ""
	}
}

func cleanSingleLine(raw string) string {
	text := msgfmt.NativeText(raw)
	lines := strings.Split(text, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		l := strings.TrimSpace(line)
		// Strip markdown heading prefixes (# / ## / ###) and bullet prefixes (- / * ).
		for strings.HasPrefix(l, "#") {
			l = strings.TrimLeft(l, "#")
			l = strings.TrimSpace(l)
		}
		if strings.HasPrefix(l, "- ") || strings.HasPrefix(l, "* ") {
			l = strings.TrimSpace(l[2:])
		}
		if l != "" {
			cleaned = append(cleaned, l)
		}
	}
	flat := strings.Join(strings.Fields(strings.Join(cleaned, " ")), " ")
	flat = strings.NewReplacer("**", "", "__", "", "`", "").Replace(flat)
	return strings.TrimSpace(flat)
}

func inboxCard(p InboxPalette, mobile bool, children func()) {
	card := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Background(p.Surface), s.Radius(12), s.Overflow(s.Clip))
	if !mobile {
		card.Style(s.BorderWidth(1), s.BorderColor(p.Border))
	}
	card.Children(children)
}

func inboxEmptyCard(icon, title, detail string, font float32, p InboxPalette, mobile bool, newBot func()) {
	inboxCard(p, mobile, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(40, 24), s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			Icon(icon, 30, p.Muted)
			ui.Text(title).Style(s.FontSize(font), s.FontWeight(600), s.TextColor(p.Ink), s.TextAlign(s.Center), s.Margin(2, 0, 0, 0))
			if detail != "" {
				ui.Text(detail).Style(s.FontSize(max(13, font*0.88)), s.TextColor(p.Muted), s.TextAlign(s.Center), ProseBody(1.45), s.MaxWidth(420))
			}
			if newBot != nil {
				ui.Row().Style(s.Margin(10, 0, 0, 0)).Children(func() {
					inboxActionButton("create-bot", tr("Create bot"), "plus", true, false, mobile, font, p, newBot)
				})
			}
		})
	})
}

func inboxSeparator(inset float32, color s.Color) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 0, inset)).Children(func() {
		ui.Box().Style(s.Grow(1), s.Height(1)).Draw(func(pt *ui.Painter, r ui.Rect) {
			h := float32(1)
			if sc := pt.Scale(); sc > 1 {
				h = 1 / sc
			}
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, color, 0)
		})
	})
}

func inboxRowButton(key, label string, minH, padX float32, p InboxPalette, mobile bool) ui.Element {
	b := ui.ButtonBase().Key(key).Label(label).Style(
		s.Direction(s.Horizontal),
		s.Width(s.Fill),
		s.MinWidth(0),
		s.MinHeight(minH),
		s.Padding(10, padX, 10, padX),
		s.Gap(12),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Cursor(s.CursorPointer),
		s.Pressed(s.Background(p.Pressed)),
		HoverColors,
	)
	if !mobile {
		b.Style(s.Hover(s.Background(p.Hover)))
	}
	return b
}

// A long status must never consume the entire title column. On narrow
// phones and at accessibility sizes, put it below the description instead.
func inboxLabels(title, sub string, font float32, p InboxPalette, mobile, prominent bool, status func()) {
	c := ui.Current()
	ui.DynamicOn(func() bool {
		return mobile && (font > 17 || c.Size().Get().Width < 375)
	}, func(stack bool) {
		lines, weight := 1, s.Weight(500)
		if mobile {
			lines = 2
		}
		if stack {
			lines = 3
		}
		if prominent {
			weight = 600
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3), s.Align(s.Start)).Children(func() {
			ui.Text(msgfmt.NativeText(title)).Style(s.Width(s.Fill), s.FontSize(font), s.FontWeight(weight), s.TextColor(p.Ink), s.MaxLines(lines), s.Ellipsis("…"))
			if sub != "" {
				ui.Text(sub).Style(s.Width(s.Fill), s.FontSize(max(11, font*0.87)), s.TextColor(p.Muted), s.MaxLines(lines), s.Ellipsis("…"))
			}
			if stack {
				status()
			}
		})
		if !stack {
			status()
		}
	})
}

func inboxPill(label string, fg, bg s.Color, font float32) {
	ui.Row().Style(s.MinHeight(22), s.MaxWidth(s.Percent(100)), s.Padding(3, 8), s.Radius(11), s.Align(s.Center), s.NoShrink(true), s.Background(bg)).Children(func() {
		ui.Text(label).Style(s.MinWidth(0), s.FontSize(max(11, font*0.8)), s.FontWeight(500), s.TextColor(fg), s.LineHeight(1.2))
	})
}

func inboxStatusBadge(kind string, waiting, accepted bool, size float32, p InboxPalette) {
	radius := size * 0.30
	iconSize := size * 0.54
	bg := p.Accent.Alpha(0.14)
	glyph := ""
	fg := p.Accent
	switch {
	case kind == "waiting-chat":
		bg, fg, glyph = p.Warn.Alpha(0.14), p.Warn, "message-circle"
	case kind == "waiting-auto":
		bg, fg, glyph = p.Warn.Alpha(0.14), p.Warn, "clock"
	case waiting:
		bg, fg, glyph = p.Warn.Alpha(0.14), p.Warn, "alert-circle"
	case kind == string(dg.Failed):
		bg, fg, glyph = p.Danger.Alpha(0.14), p.Danger, "alert-circle"
	case kind == string(dg.Interrupted):
		bg, fg, glyph = p.Subtle, p.Muted, "player-pause"
	case kind == string(dg.Completed):
		bg, fg, glyph = p.OK.Alpha(0.12), p.OK, "check"
		if accepted {
			bg, glyph = p.OK.Alpha(0.16), "shield-check"
		}
	}
	ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(radius), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		if glyph != "" {
			Icon(glyph, iconSize, fg)
			return
		}
		ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(p.Accent))
	})
}

func inboxActionButton(key, label, icon string, primary, disabled, mobile bool, font float32, p InboxPalette, action func()) {
	b := ui.ButtonBase().Key(key).Label(label).Disabled(disabled).Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		HoverColors,
	)
	var fg, iconColor s.Color
	if mobile {
		b.Style(s.MinHeight(44), s.MaxWidth(s.Percent(100)), s.Padding(8, 13), s.Gap(6), s.Radius(10))
		PressScale(b)
		if primary {
			bg := p.ActionFill
			fg, iconColor = p.AccentInk, p.AccentInk
			if disabled {
				bg, fg, iconColor = p.Subtle, p.Muted, p.Muted
			}
			b.Style(s.Background(bg), s.Pressed(s.Background(p.ActionFill.Alpha(0.88))))
		} else {
			fg, iconColor = p.Ink, p.Muted
			if disabled {
				fg, iconColor = p.Muted, p.Muted
			}
			b.Style(s.Background(p.Subtle), s.Pressed(s.Background(p.Pressed)))
		}
	} else {
		b.Style(s.Height(28), s.Padding(0, 11, 0, 11), s.Gap(5), s.Radius(7))
		if primary {
			bg := p.ActionFill
			fg, iconColor = p.AccentInk, p.AccentInk
			if disabled {
				bg, fg, iconColor = p.Subtle, p.Faint, p.Faint
			}
			b.Style(
				s.Background(bg),
				s.Hover(s.Background(p.ActionFill.Mix(s.RGB(0, 0, 0), 0.08))),
				s.Pressed(s.Background(p.ActionFill.Mix(s.RGB(0, 0, 0), 0.16))),
			)
		} else {
			fg, iconColor = p.Ink, p.Muted
			if disabled {
				fg, iconColor = p.Faint, p.Faint
			}
			b.Style(
				s.Background(p.Surface),
				s.BorderWidth(1),
				s.BorderColor(p.ControlLine),
				s.Hover(s.Background(p.Hover)),
				s.Pressed(s.Background(p.Pressed)),
			)
		}
	}
	textSize := float32(12)
	iconSize := float32(13)
	weight := s.Weight(500)
	if mobile {
		textSize = max(13, font-2)
		iconSize = 15
		if primary {
			weight = 600
		}
	}
	b.Children(func() {
		if icon != "" {
			Icon(icon, iconSize, iconColor)
		}
		ui.Text(label).Style(s.MinWidth(0), s.FontSize(textSize), s.FontWeight(weight), s.TextColor(fg), s.TextAlign(s.Center), s.SingleLine(!mobile))
	})
	b.OnClick(action)
}

func inboxDangerActionButton(key, label, icon string, confirm, disabled, mobile bool, font float32, p InboxPalette, action func()) {
	b := ui.ButtonBase().Key(key).Label(label).Disabled(disabled).Style(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.NoShrink(true),
		s.Cursor(s.CursorPointer),
		HoverColors,
	)
	fg, iconColor := p.Danger, p.Danger
	if mobile {
		b.Style(s.MinHeight(44), s.MaxWidth(s.Percent(100)), s.Padding(8, 13), s.Gap(6), s.Radius(10))
		PressScale(b)
		if disabled {
			fg, iconColor = p.Muted, p.Muted
			b.Style(s.Background(p.Subtle))
		} else if confirm {
			b.Style(s.Background(p.Danger.Alpha(0.18)), s.Pressed(s.Background(p.Danger.Alpha(0.28))))
		} else {
			b.Style(s.Background(p.Danger.Alpha(0.11)), s.Pressed(s.Background(p.Danger.Alpha(0.20))))
		}
	} else {
		b.Style(s.Height(28), s.Padding(0, 11, 0, 11), s.Gap(5), s.Radius(7))
		if disabled {
			fg, iconColor = p.Faint, p.Faint
			b.Style(s.Background(p.Subtle))
		} else if confirm {
			b.Style(
				s.Background(p.Danger.Alpha(0.15)),
				s.BorderWidth(1),
				s.BorderColor(p.Danger.Alpha(0.35)),
				s.Hover(s.Background(p.Danger.Alpha(0.22))),
				s.Pressed(s.Background(p.Danger.Alpha(0.28))),
			)
		} else {
			b.Style(
				s.Background(p.Surface),
				s.BorderWidth(1),
				s.BorderColor(p.ControlLine),
				s.Hover(s.Background(p.Danger.Alpha(0.08))),
				s.Pressed(s.Background(p.Danger.Alpha(0.14))),
			)
		}
	}
	textSize := float32(12)
	iconSize := float32(13)
	weight := s.Weight(500)
	if confirm {
		weight = 600
	}
	if mobile {
		textSize = max(13, font-2)
		iconSize = 15
	}
	b.Children(func() {
		if icon != "" {
			Icon(icon, iconSize, iconColor)
		}
		ui.Text(label).Style(s.MinWidth(0), s.FontSize(textSize), s.FontWeight(weight), s.TextColor(fg), s.TextAlign(s.Center), s.SingleLine(!mobile))
	})
	b.OnClick(action)
}
