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
		AccentInk:   s.RGB(255, 255, 255),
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
	Waiting, Unread func(model.Thread) bool
	Open            func(model.Thread)
	Start           func(bot.View)
	Palette         InboxPalette
	Mobile          bool
	Dark            bool
	Font            float32
}

type botChat struct {
	bot                   bot.View
	thread                model.Thread
	home, waiting, unread bool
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
			rows = append(rows, botChat{b, t, home, v.Waiting(t), !t.Busy && !t.Loading && v.Unread(t)})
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
		inboxEmptyCard("message-circle", tr("No bots yet"), "", font, p, v.Mobile)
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
			detail := msgfmt.ActivityDetail(t, r.waiting, "")
			if t.Busy && detail == "" {
				detail = tr("Working…")
			}
			if b.Paused && !t.Busy && !r.waiting {
				detail = textutil.FirstNonEmpty(fallback, tr("Paused"))
			}
			detail = textutil.FirstNonEmpty(detail, t.Title, fallback, tr("Open chat"))
			detail = cleanSingleLine(detail)

			key := fmt.Sprintf("message:%s:%d", b.ID, t.ID)
			row := inboxRowButton(key, title, minH, padX, p, v.Mobile)
			row.Children(func() {
				if b.Paused {
					ui.Box().Style(s.Width(avatarSize), s.Height(avatarSize), s.NoShrink(true), s.Radius(avatarSize/2), s.Background(p.Subtle), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						Icon("player-pause", avatarSize*0.46, p.Muted)
					})
				} else {
					BotAvatarViewTone(b, avatarSize, p.Subtle, p.Ink)
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					titleWeight := s.Weight(500)
					if r.waiting || r.unread {
						titleWeight = 600
					}
					titleColor := p.Ink
					if b.Paused && !t.Busy && !r.waiting {
						titleColor = p.Muted
					}
					ui.Text(msgfmt.NativeText(title)).Style(s.Width(s.Fill), s.FontSize(font), s.FontWeight(titleWeight), s.TextColor(titleColor), s.SingleLine(true), s.Ellipsis("…"))
					detailColor := p.Muted
					if r.unread {
						detailColor = p.Ink
					}
					ui.Text(detail).Style(s.Width(s.Fill), s.FontSize(font-2), s.TextColor(detailColor), s.SingleLine(true), s.Ellipsis("…"))
				})
				ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
					switch {
					case r.waiting:
						inboxPill(tr("Waiting for you"), p.Warn, p.Warn.Alpha(0.14), font)
					case t.Busy:
						inboxRunningDot(p.Accent, tr("Working…"))
					case r.unread:
						SidebarUnreadDot(v.Dark, title)
					case b.Paused:
						inboxPill(tr("Paused"), p.Muted, p.Subtle, font)
					}
					Icon("chevron-right", 14, p.Faint)
				})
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
	Source         string
	Capability     *model.CollaborationStatus
	Call           collaborationCall
	Refresh        func()
	OpenRef        func(string)
	OpenAutomation func(string)
	Open           func(model.Thread)
	Waiting        []model.Thread
	Palette        InboxPalette
	Mobile         bool
	Font           float32
}

// WorkFeed belongs to one window and one connection. The on-demand response
// never goes into the project or phone state snapshots.
type WorkFeed struct {
	data          appmodel.WorkInbox
	source        string
	last          time.Time
	loading       bool
	selected, err string
	followID      string
	followDraft   string
	followNote    string
	generation    uint64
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

func (f *WorkFeed) sendFollowUp(v WorkView, id, message string) {
	message = strings.TrimSpace(message)
	if f.loading || id == "" || message == "" {
		return
	}
	f.loading = true
	f.err = ""
	f.followNote = ""
	gen := f.generation
	req := appmodel.CollaborationRequest{
		Operation: "follow_up_task",
		Arguments: CollaborationArgsJSON(appmodel.TaskFollowUp{
			Source:  v.Source,
			ID:      id,
			Message: message,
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
			f.followID = ""
			f.followDraft = ""
			f.followNote = tr("Sent follow-up to worker")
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
		inboxEmptyCard("stack-2", tr("Work items"), tr("Update the Miya background service to use Agent tasks"), font, p, v.Mobile)
		return
	}
	TimedView(nil, func(after func(time.Duration)) {
		if !f.loading && (time.Since(f.last) > 15*time.Second || (f.err == "" && cap.Revision > f.data.Revision && time.Since(f.last) > time.Second)) {
			f.request(v, nil)
		}
		delay := 15 * time.Second
		if cap.Revision > f.data.Revision && f.err == "" {
			delay = time.Second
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

			var groups [4][]appmodel.WorkItem
			targets := map[string]bool{}
			for _, it := range f.data.Items {
				group := 1
				switch {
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
				ui.Column().Key(fmt.Sprintf("work-section:%d", i)).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), Follow).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(0, headerPadX, 0, headerPadX)).Children(func() {
						ui.Text(headings[i]).Style(s.FontSize(headerFont), s.FontWeight(headerWeight), s.TextColor(p.Muted))
						ui.Row().Style(s.Height(18), s.Padding(0, 6, 0, 6), s.Radius(9), s.Background(p.Subtle), s.Align(s.Center)).Children(func() {
							ui.Text(fmt.Sprintf("%d", count)).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(p.Muted), s.FontFeatures("tnum"))
						})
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
								sub := cleanSingleLine(msgfmt.ActivityDetail(t, true, ""))
								row := inboxRowButton(fmt.Sprintf("waiting:%d", t.ID), title, minH, padX, p, v.Mobile)
								row.Children(func() {
									inboxStatusBadge("waiting-chat", true, false, badgeSize, p)
									inboxTitleSub(title, sub, font, p)
									ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
										inboxPill(tr("Waiting for you"), p.Warn, p.Warn.Alpha(0.14), font)
										Icon("chevron-right", 14, p.Faint)
									})
								})
								row.OnClick(func() { v.Open(t) })
							}
						}
						for j, it := range items {
							if rowIdx > 0 {
								inboxSeparator(sepInset, p.Sep)
							}
							rowIdx++
							if it.Automation != "" {
								it, j := it, j
								attLabel := automation.AttentionLabel(it.Kind)
								sub := cleanSingleLine(it.Detail)
								row := inboxRowButton(fmt.Sprintf("auto:%s:%d", it.Automation, j), it.Title, minH, padX, p, v.Mobile)
								row.Children(func() {
									inboxStatusBadge("waiting-auto", true, false, badgeSize, p)
									inboxTitleSub(it.Title, sub, font, p)
									ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
										if attLabel != "" {
											inboxPill(attLabel, p.Warn, p.Warn.Alpha(0.14), font)
										}
										Icon("chevron-right", 14, p.Faint)
									})
								})
								row.OnClick(func() { v.OpenAutomation(it.Automation) })
								continue
							}
							f.task(v, it, p, font, minH, padX, badgeSize, sepInset)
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
					inboxEmptyCard("check", tr("No collaboration tasks yet"), "", font, p, v.Mobile)
				}
			}
		})
	})
}

func (f *WorkFeed) task(v WorkView, it appmodel.WorkItem, p InboxPalette, font, minH, padX, badgeSize, sepInset float32) {
	selected := f.selected == it.ID
	accepted := !it.AcceptedAt.IsZero()
	stateLabel := collaborationStateLabel(dg.State(it.Kind))
	if it.Waiting {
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
		sub = strings.Join(parts, " · ")
	} else {
		var parts []string
		if it.Owner != "" {
			parts = append(parts, it.Owner)
		}
		if excerpt := cleanSingleLine(it.Detail); excerpt != "" {
			parts = append(parts, excerpt)
		}
		sub = strings.Join(parts, " · ")
	}

	title := textutil.FirstNonEmpty(it.Title, tr("Delegated task"))
	ui.Column().Key("task-wrap:"+it.ID).Style(s.Width(s.Fill), s.MinWidth(0), RowMotion).Children(func() {
		row := inboxRowButton(it.ID, title, minH, padX, p, v.Mobile)
		row.Children(func() {
			inboxStatusBadge(it.Kind, it.Waiting, accepted, badgeSize, p)
			inboxTitleSub(title, sub, font, p)
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(func() {
				switch {
				case it.Waiting:
					inboxPill(tr("Waiting for you"), p.Warn, p.Warn.Alpha(0.14), font)
				case accepted:
					inboxPill(tr("Accepted manually"), p.OK, p.OK.Alpha(0.14), font)
				case it.Kind == string(dg.Failed):
					inboxPill(stateLabel, p.Danger, p.Danger.Alpha(0.12), font)
				case it.Kind == string(dg.Interrupted):
					inboxPill(stateLabel, p.Muted, p.Subtle, font)
				case it.Kind != string(dg.Completed):
					inboxPill(stateLabel, p.Accent, p.Accent.Alpha(0.14), font)
				}
				Turn(Icon("chevron-right", 14, p.Faint), selected, 90)
			})
		})
		row.OnClick(func() {
			if f.selected == it.ID {
				f.selected = ""
				if f.followID == it.ID {
					f.followID = ""
				}
			} else {
				f.selected = it.ID
			}
			v.Refresh()
		})

		if !selected {
			return
		}
		canReview := it.Reviewable && slices.Contains(v.Capability.Operations, "review_result")
		canFollowUp := it.Target != "" && slices.Contains(v.Capability.Operations, "follow_up_task")
		hasActions := it.Target != "" || it.From != "" || canReview || canFollowUp
		detailText := strings.TrimSpace(msgfmt.NativeText(it.Detail))

		ui.Column().Key("task-detail:"+it.ID).Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(6, padX, 14, sepInset), s.Gap(10), Disclosure).Children(func() {
			// Delivery context line: project, git branch/changes, agent, timestamp.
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
				ui.Text(strings.Join(meta, " · ")).Style(s.Width(s.Fill), s.FontSize(max(11, font-2.5)), s.TextColor(p.Muted), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"))
			}

			if detailText != "" {
				el := ui.Text(detailText).Style(s.Width(s.Fill), s.FontSize(font-1), s.LineHeight(1.48), s.TextColor(p.Ink))
				if !v.Mobile {
					el.Selectable()
				}
			} else if !hasActions {
				ui.Text(stateLabel).Style(s.FontSize(font-2), s.TextColor(p.Muted))
			}

			if len(it.Refused) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(tr("Blocked by sandbox / approval boundary")).Style(s.FontSize(max(11, font-2.5)), s.FontWeight(500), s.TextColor(p.Warn))
					for _, ref := range it.Refused {
						ui.Text("• "+ref).Style(s.Width(s.Fill), s.FontSize(max(11, font-2.5)), s.TextColor(p.Muted), s.MaxLines(2), s.Ellipsis("…"))
					}
				})
			}

			if len(it.Artifacts) > 0 {
				var names []string
				for _, art := range it.Artifacts {
					if base := filepath.Base(strings.TrimSpace(art)); base != "" && base != "." {
						names = append(names, base)
					}
				}
				if len(names) > 0 {
					ui.Text(tr("Artifacts")+": "+strings.Join(names, ", ")).Style(s.Width(s.Fill), s.FontSize(max(11, font-2.5)), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
				}
			}

			if hasActions {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					if it.Target != "" {
						inboxActionButton("exec:"+it.ID, tr("Open execution"), "arrow-up-right", false, false, v.Mobile, font, p, func() {
							v.OpenRef(it.Target)
						})
					}
					if it.From != "" {
						inboxActionButton("origin:"+it.ID, tr("Original chat"), "message-circle", false, false, v.Mobile, font, p, func() {
							v.OpenRef(it.From)
						})
					}
					if canFollowUp {
						followOpen := f.followID == it.ID
						label := tr("Request changes")
						if followOpen {
							label = tr("Cancel")
						}
						inboxActionButton("follow-toggle:"+it.ID, label, "message-circle", false, f.loading, v.Mobile, font, p, func() {
							if followOpen {
								f.followID = ""
							} else {
								f.followID = it.ID
								f.followDraft = ""
							}
							v.Refresh()
						})
					}
					if canReview {
						accept := it.AcceptedAt.IsZero()
						actionLabel := tr("Accept result")
						actionIcon := "check"
						if !accept {
							actionLabel = tr("Undo acceptance")
							actionIcon = ""
						}
						inboxActionButton("review:"+it.ID, actionLabel, actionIcon, accept, f.loading, v.Mobile, font, p, func() {
							f.request(v, &appmodel.ResultReview{ID: it.ID, Source: v.Source, Revision: it.Revision, Accept: accept})
						})
					}
				})
			}

			if canFollowUp && f.followID == it.ID {
				draftSig := ui.NewSignal(f.followDraft)
				submit := func() {
					text := strings.TrimSpace(draftSig.Peek())
					if text != "" && !f.loading {
						f.followDraft = text
						f.sendFollowUp(v, it.ID, text)
					}
				}
				inputH := float32(32)
				if v.Mobile {
					inputH = 44
				}
				ui.Row().Key("follow-row:"+it.ID).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Align(s.Center), Reveal).Children(func() {
					in := ui.TextInput(draftSig).Placeholder(tr("Tell the worker what to adjust or check next…"))
					in.OnChange(func() { f.followDraft = draftSig.Peek() })
					in.OnSubmit(submit)
					in.Key("follow-input:"+it.ID).Label(tr("Request changes")).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(inputH), s.FontSize(font-1)).AutoFocus()
					inboxActionButton("follow-send:"+it.ID, tr("Send"), "arrow-up", true, f.loading, v.Mobile, font, p, submit)
				})
			}
		})
	})
}

func cleanSingleLine(raw string) string {
	return strings.Join(strings.Fields(msgfmt.NativeText(raw)), " ")
}

func inboxCard(p InboxPalette, mobile bool, children func()) {
	card := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Background(p.Surface), s.Radius(12), s.Overflow(s.Clip))
	if !mobile {
		card.Style(s.BorderWidth(1), s.BorderColor(p.Border))
	}
	card.Children(children)
}

func inboxEmptyCard(icon, title, detail string, font float32, p InboxPalette, mobile bool) {
	inboxCard(p, mobile, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(40, 24), s.Gap(8), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Box().Style(s.Width(44), s.Height(44), s.Radius(12), s.Background(p.Subtle), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				Icon(icon, 20, p.Muted)
			})
			ui.Text(title).Style(s.FontSize(font), s.FontWeight(600), s.TextColor(p.Ink), s.TextAlign(s.Center), s.Margin(2, 0, 0, 0))
			if detail != "" {
				ui.Text(detail).Style(s.FontSize(font-2), s.TextColor(p.Muted), s.TextAlign(s.Center), s.LineHeight(1.45), s.MaxWidth(420))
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

func inboxTitleSub(title, sub string, font float32, p InboxPalette) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Text(msgfmt.NativeText(title)).Style(s.Width(s.Fill), s.FontSize(font), s.FontWeight(500), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
		if sub != "" {
			ui.Text(sub).Style(s.Width(s.Fill), s.FontSize(font-2), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"))
		}
	})
}

func inboxPill(label string, fg, bg s.Color, font float32) {
	ui.Row().Style(s.Height(22), s.Padding(0, 8, 0, 8), s.Radius(11), s.Align(s.Center), s.NoShrink(true), s.Background(bg)).Children(func() {
		ui.Text(label).Style(s.FontSize(max(11, font-3)), s.FontWeight(500), s.TextColor(fg), s.SingleLine(true))
	})
}

func inboxRunningDot(accent s.Color, label string) {
	ui.Row().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Radius(8), s.Background(accent.Alpha(0.16)), s.Align(s.Center), s.Justify(s.Center)).Label(label).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(accent))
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
		b.Style(s.MinHeight(44), s.Padding(0, 13, 0, 13), s.Gap(6), s.Radius(10))
		PressScale(b)
		if primary {
			bg := p.Accent
			fg, iconColor = p.AccentInk, p.AccentInk
			if disabled {
				bg, fg, iconColor = p.Subtle, p.Muted, p.Muted
			}
			b.Style(s.Background(bg), s.Pressed(s.Background(p.Accent.Alpha(0.82))))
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
			bg := p.Accent
			fg, iconColor = p.AccentInk, p.AccentInk
			if disabled {
				bg, fg, iconColor = p.Subtle, p.Faint, p.Faint
			}
			b.Style(
				s.Background(bg),
				s.Hover(s.Background(p.Accent.Alpha(0.88))),
				s.Pressed(s.Background(p.Accent.Alpha(0.78))),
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
		ui.Text(label).Style(s.FontSize(textSize), s.FontWeight(weight), s.TextColor(fg), s.SingleLine(true))
	})
	b.OnClick(action)
}
