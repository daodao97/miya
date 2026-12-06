package view

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	mobileui "github.com/egoist/mygo/ui/mobile"
	"github.com/egoist/mygo/ui/richtext"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/chat/subagent"
	"miya/internal/interaction"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// conversationHost is the state a conversation renderer reads. It owns no agent or desktop state.
type Host interface {
	ViewThread() model.Thread
	ViewRevision() int
	ViewApprovals() []interaction.Request
	ViewSelectThread(model.Thread)
}

// conversationView owns presentation state shared by desktop and phone.
type View struct {
	C                Host
	Theme            *ui.Theme
	Md               markdown.Options
	Mobile           bool
	ImagePreview     func(string) ui.ImageSource
	ReferenceThread  func(model.ThreadRef) (model.Thread, bool)
	ResolveTitle     func(model.ThreadRef) string
	OnRetry          func(appmodel.RetryRequest)
	OnHandoff        func()
	WorkingAccessory func(*ui.Context)
	DesktopAccessory func(*ui.Context, model.Thread)
	UserGroup        func(*ui.Context, msgfmt.MessageGroup)
	// Bubbles shows replies as an instant-messaging chat: each in a bubble
	// after Avatar, with its activity folded into one line per run.
	Bubbles          bool
	Avatar           func(*ui.Context)
	MemoryNotice     func(*ui.Context, *model.MemoryNotice)
	NeedsReadFrame   func(model.Thread, *ui.ListState, int) bool
	PasteAttachments func(transfer.Data) bool
	SetNotice        func(string)
	// Translate asks for a reply of t in the language lang and calls done
	// on the main thread. Nil shows no translate button; CanTranslate, if
	// set, says whether it works now, as with a phone's desktop too old to
	// translate. The device's settings say whether replies offer it, and
	// into which language (widgets.TranslationTarget).
	Translate    func(t model.Thread, text, lang string, done func(string, error))
	CanTranslate func() bool
	// LookupTranslations asks where the agents run for the translations
	// kept of keys (translate.Key), calling done with those found on the
	// main thread, and reporting whether it could ask; TranslationRevision
	// counts them, and the view asks again for a reply it shows untranslated
	// as it changes.
	LookupTranslations  func(keys []string, done func(map[string]string)) bool
	TranslationRevision func() uint64
	// TranslatingElsewhere reports whether the translation of key is under
	// way where the agents run, asked by another window or phone: the
	// reply shows translating here too.
	TranslatingElsewhere func(key string) bool
	translations         map[string]*translation
	// translationIDs are the translations by the id of their button's link.
	translationIDs    map[int]*translation
	translationSerial int
	translateHooked   bool
	// autoTranslating counts the automatic translations under way.
	autoTranslating int
	Lists           map[int]*ui.ListState
	Groups          GroupCache
	Copied, Open    map[int]bool
	copiedAt        map[int]time.Time
	// BottomInset is the height of what floats over the bottom of the
	// messages, as the phone's composer: the list scrolls under it and
	// keeps that much room after its last message. The rows under the list
	// (Latest, background tasks, the turn's status) are then left for
	// Footer to build in the floating bar, in the same frame.
	BottomInset   float32
	footer        func()
	previewThread int
	previewImage  ui.ImageSource
	previewZoom   mobileui.ZoomState
	// jumpTask is the task whose call card a receipt asked to show.
	jumpTask string
	// filesOpen are the replies whose changed files show, by group ID, and
	// the files whose diff shows, by group ID and path.
	filesOpen map[string]bool
	// revealReply are the conversations to open at the start of their
	// latest reply, rather than at their end, once it shows.
	revealReply map[int]bool
	// rows is the list whose row is being built, nil outside one: a fold
	// opened in a row holds the list in place (holdPlace).
	rows *ui.ListState
	// shownThread is the conversation MessageList showed last.
	shownThread int
}

// RevealLatestReply opens conversation id at the start of its latest reply
// when it next shows, as a reply not read yet is read from its start.
func (app *View) RevealLatestReply(id int) {
	if app.revealReply == nil {
		app.revealReply = map[int]bool{}
	}
	app.revealReply[id] = true
}

// Footer builds the rows under the list that MessageList left for the
// floating bar, where it is called; nothing without BottomInset.
func (app *View) Footer() {
	if f := app.footer; f != nil {
		app.footer = nil
		f()
	}
}

func NewConversationView(host Host) *View {
	return &View{C: host, Theme: widgets.AppTheme(), Lists: map[int]*ui.ListState{}, Copied: map[int]bool{}, Open: map[int]bool{}}
}

func (app *View) ReferenceTitle(ref model.ThreadRef) string {
	if app.ReferenceThread != nil {
		if t, ok := app.ReferenceThread(ref); ok {
			return appmodel.ThreadRefTitle(t)
		}
	}
	if app.ResolveTitle != nil {
		return app.ResolveTitle(ref)
	}
	return tr("Session unavailable")
}

func (app *View) ListFor(id int) *ui.ListState {
	if s := app.Lists[id]; s != nil {
		return s
	}
	s := &ui.ListState{FollowEnd: true}
	app.Lists[id] = s
	return s
}

func (app *View) MessageList(c *ui.Context, t model.Thread) {
	c = c.Key(t.ID)
	if app.previewThread != t.ID {
		app.previewThread, app.previewImage = t.ID, nil
	}
	groups := app.Groups.ofThread(t, app.C.ViewRevision())
	status, completedGroup := currentTurnStatus(t, groups)
	state := app.ListFor(t.ID)
	// New messages come up from below as the list follows its end; away
	// from it, rows glide as rows above them come or go. A conversation
	// shown again, after another, shows as it is now at once, rather than
	// glide from where it was when it last showed to what came since: the
	// frame it shows in starts the list's motion afresh.
	state.FollowAnimation, state.MoveAnimation = &widgets.SpringSmooth, &widgets.SpringSmooth
	if app.shownThread != t.ID {
		app.shownThread = t.ID
		state.FollowAnimation, state.MoveAnimation = nil, nil
	}
	app.revealDelegation(state, groups)
	state.Key = func(i int) any { return msgfmt.MessageViewKey(groups[i].Messages[0]) }
	if app.revealReply[t.ID] && t.HistoryLoaded && !t.Loading && !t.Busy && len(groups) > 0 {
		delete(app.revealReply, t.ID)
		if i := latestReply(groups); i >= 0 {
			state.ScrollTo(i, ui.Start)
		}
	}
	if t.Busy {
		// The elapsed time of the running turn counts up.
		c.After(time.Second)
	}
	pad, bottom := app.listPadding(), app.listPadding()
	if app.BottomInset > 0 {
		bottom += app.BottomInset
	}
	// The list and, over its left margin, the rail of the person's
	// messages.
	var list ui.Element
	ui.Column(c.Key("messages")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		list = app.messageRows(c, t, state, groups, completedGroup, pad, bottom)
		if !app.Mobile {
			app.promptRail(c, state, groups)
		}
	})
	// Keep the current message in place while selecting text or viewing an
	// image. Latest can still explicitly scroll to the end.
	state.FollowEnd = app.previewImage == nil && !list.FocusWithin()
	remaining, towardEnd := widgets.ScrollbarsWhileScrolling(c, list)
	// Scrolling back down only needs to get close to the bottom to resume
	// following. An upward scroll can still stop anywhere.
	const followEndDistance = 48
	if state.FollowEnd && towardEnd && remaining > 0 && remaining <= followEndDistance {
		state.ScrollToEnd()
	}
	if app.Mobile {
		// Claim whitespace before the drawer's Draggable ancestor, but keep
		// child buttons as the innermost click targets. A blanket HandleInput
		// would intercept their presses before ButtonBase could handle them.
		_ = list.Clicked()
	}
	// A completed result needs one frame on screen before it is acknowledged.
	// Request that frame even if finishing the turn left the window idle.
	if !app.Mobile && app.NeedsReadFrame != nil && app.NeedsReadFrame(t, state, len(groups)) {
		if w := uiruntime.CurrentWindow(); w != nil && w.IsFocused() && !w.IsMinimized() {
			c.After(0)
		}
	}
	footer := func() {
		// Read AtEnd every frame, even with no messages: reading it is what
		// asks the list for another frame when its position changes.
		atEnd := state.AtEnd()
		if len(groups) > 0 {
			// The button floats over the bottom of the list from a row of no
			// height, kept in the layout either way. Showing it must not resize
			// the list: that flipped AtEnd near the bottom and made it flicker,
			// and reserved room pushed the composer off a short phone screen.
			row := ui.Row(c).Height(0).Justify(ui.Center)
			// It fades in as the list leaves its end, and out as it comes
			// back, rather than blink.
			fade := widgets.FadeIn
			if atEnd {
				fade = widgets.FadeOut
			}
			if shown := row.AnimateTo("shown", map[bool]float32{false: 1, true: 0}[atEnd], ui.Animation{Duration: fade, NonMotion: true}); shown <= 0 {
				row.Invisible()
			} else if shown < 1 {
				row.Opacity(shown)
			}
			row.Children(func() {
				ui.Row(c).TranslatePercent(0, -100).Translate(0, -8).Children(func() {
					jump := widgets.Quiet(c.Key("latest")).Transition(widgets.HoverColors).Background(widgets.Canvas).Border(0.5, widgets.Line).Radius(18).Shadow(0, 2, 10, 0, widgets.Shadow)
					if app.Mobile {
						jump.Height(40).PaddingX(14).Radius(20)
					}
					jump.Children(func() { widgets.MutedText(c, tr("↓ Latest")) })
					if jump.Clicked() {
						state.ScrollToEnd()
					}
				})
			})
		}
		// While the turn runs, the message list already shows the live tool
		// cards and the working label. Only after the reply ends does the
		// remaining background work need its own line.
		if len(t.BackgroundTasks) > 0 && !t.Busy {
			ui.Row(c.Key("background-tasks")).FillWidth().Justify(ui.Center).Padding(4, app.listPadding()).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(app.ContentWidth()).Gap(4).Children(func() {
					widgets.WorkingLabel(c, "clock", fmt.Sprintf(tr("Background tasks running (%d) · Waiting for results"), len(t.BackgroundTasks)))
					names := make([]string, 0, len(t.BackgroundTasks))
					for _, task := range t.BackgroundTasks {
						names = append(names, textutil.ClipRunes(strings.Join(strings.Fields(task.Description), " "), 100))
					}
					ui.Text(c, strings.Join(names, " · ")).FontSize(12).TextColor(widgets.Muted).MaxLines(2).Tooltip(strings.Join(names, "\n"))
				})
			})
		}
		if status != "" || completedGroup >= 0 {
			ui.Row(c).FillWidth().Justify(ui.Center).Padding(0, app.listPadding()).Children(func() {
				// Match the response actions so finishing a turn does not move
				// the label. Phone actions retain their full touch target.
				height := app.activityRowHeight()
				// Keyed by the conversation: another one's shows at once, its
				// label crossing over only as its own turn changes.
				row := ui.Row(c.Key(fmt.Sprint("turn-status:", t.ID))).FillWidth().MaxWidth(app.ContentWidth()).MinHeight(height).Gap(8).AlignItems(ui.Center)
				if app.Mobile {
					row.Gap(6)
				}
				row.Children(func() {
					phoneHint, desktopHint := "", false
					// The label crosses over as the turn reconnects, ends or
					// starts, not as its time counts up.
					if label := msgfmt.ThreadReconnectLabel(t); t.Busy && label != "" {
						ui.Row(c.Key("reconnecting")).Gap(8).AlignItems(ui.Center).Label(label).Transition(widgets.SwapFade).Children(func() {
							ui.Spinner(c).FontSize(13).TextColor(widgets.WarnInk)
							ui.Text(c, label).FontSize(12).TextColor(widgets.WarnInk).Tooltip(t.Status)
						})
					} else if status != "" {
						var label ui.Element
						if t.Busy {
							label = widgets.RunningLabel(c.Key("working"), status).MinWidth(0).Shrink(1).Transition(widgets.SwapFade)
							label.Tooltip(tr("Average output speed for this turn, including wait time."))
						} else {
							label = widgets.WorkingLabel(c.Key("done"), "clock", status).MinWidth(0).Shrink(1).Transition(widgets.SwapFade)
							if completedGroup >= 0 {
								label.Tooltip(msgfmt.FormatMessageTimestamp(groups[completedGroup].Timestamp))
							}
						}
						if hint := appmodel.StalledHint(t, len(app.C.ViewApprovals()) > 0, time.Now()); t.Busy && hint != "" {
							if app.Mobile {
								phoneHint = hint
							} else {
								desktopHint = true
								ui.Text(c, "· "+hint).Grow(1).MinWidth(0).FontSize(12).TextColor(widgets.WarnInk)
							}
						}
					}
					if completedGroup >= 0 {
						if len(groups[completedGroup].Files) == 0 {
							diffStatsView(c.Key("diff-stats"), groups[completedGroup].DiffStats, true)
						}
						app.responseActions(c.Key("response-actions"), groups[completedGroup])
					}
					// The phone's short hint and the Agent tasks toggle keep to the
					// right edge; a desktop hint takes the free space before them.
					trailing := ui.Row(c.Key("trailing")).MinWidth(0).Shrink(0).Gap(8).Justify(ui.End).AlignItems(ui.Center)
					if desktopHint {
						trailing.Shrink(0)
					} else {
						trailing.Grow(1)
					}
					trailing.Children(func() {
						if phoneHint != "" {
							ui.Text(c, tr("No response yet")).Shrink(0).SingleLine().FontSize(12).TextColor(widgets.WarnInk).Tooltip(phoneHint)
						}
						if app.WorkingAccessory != nil {
							app.WorkingAccessory(c.Key("accessory"))
						} else if !app.Mobile {
							if app.DesktopAccessory != nil {
								app.DesktopAccessory(c.Key("accessory"), t)
							}
						}
					})
				})
			})
		}
	}
	app.footer = nil
	if app.BottomInset > 0 {
		app.footer = footer
	} else {
		footer()
	}
	if app.previewImage != nil {
		threadID := t.ID
		list.OnUnmount(func() {
			if app.previewThread == threadID {
				app.previewImage = nil
			}
		})
		app.imageDialog(c.Key("image-dialog"))
	}
}

// messageRows is the list of a conversation's message groups, with what
// shows in place of them while it loads or fails to.
func (app *View) messageRows(c *ui.Context, t model.Thread, state *ui.ListState, groups []msgfmt.MessageGroup, completedGroup int, pad, bottom float32) ui.Element {
	return ui.List(c, state, len(groups), func(i int) {
		app.rows = state
		ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
			column := ui.Column(c).FillWidth().MaxWidth(app.ContentWidth())
			column.Children(func() {
				app.groupViewWithFooter(c, groups[i], i != completedGroup)
			})
		})
	}).Grow(1).MinHeight(0).Padding(pad, pad, bottom, pad).Gap(pad).Children(func() {
		if len(t.Messages) == 0 && !t.Loading && t.Status != "" && !t.Busy {
			ui.Column(c).AlignItems(ui.Center).Gap(8).Margin(ui.Auto).Children(func() {
				widgets.MutedText(c, tr("Unable to load conversation"))
				widgets.MutedText(c, t.Status)
				if widgets.Quiet(c.Key("retry")).Transition(widgets.HoverColors).Children(func() { widgets.MutedText(c, tr("Retry")) }).Clicked() {
					app.C.ViewSelectThread(app.C.ViewThread())
				}
			})
		} else if t.Loading && len(t.Messages) == 0 {
			ui.Row(c).Gap(8).Margin(ui.Auto).Children(func() {
				ui.Spinner(c)
				widgets.MutedText(c, tr("Loading conversation…"))
			})
		} else if len(t.Messages) > 0 {
			widgets.MutedText(c, tr("No visible messages (reasoning-only or unsupported items)")).Margin(ui.Auto)
		}
	})
}

// latestReply is the index of the last reply among groups, -1 for none.
func latestReply(groups []msgfmt.MessageGroup) int {
	for i := len(groups) - 1; i >= 0; i-- {
		if !groups[i].User {
			return i
		}
	}
	return -1
}

// ContentWidth is how wide the messages, and what lines up with them, grow: a
// chat gives replies room for tables and code.
func (app *View) ContentWidth() float32 {
	if app.Bubbles {
		return 880
	}
	return 744
}

func (app *View) TurnStatusVisible(t model.Thread) bool {
	label, completedGroup := currentTurnStatus(t, app.Groups.ofThread(t, app.C.ViewRevision()))
	return label != "" || completedGroup >= 0
}

func (app *View) GroupView(c *ui.Context, g msgfmt.MessageGroup) {
	// Not a row of the message list: its folds hold no list.
	rows := app.rows
	app.rows = nil
	app.groupViewWithFooter(c, g, true)
	app.rows = rows
}

func (app *View) groupViewWithFooter(c *ui.Context, g msgfmt.MessageGroup, inlineFooter bool) {
	if g.User {
		if tasks := msgfmt.DelegationResults(g.Messages[0]); len(tasks) > 0 {
			app.delegationReceipt(c, g, tasks)
			return
		}
		if src := msgfmt.MessageSourceOf(g.Messages[0]); src != nil {
			app.sourceMessage(c, g, src)
			return
		}
		if app.UserGroup != nil {
			app.UserGroup(c, g)
		} else {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				if g.ShowTimestamp {
					ui.Text(c, msgfmt.FormatMessageTimestamp(g.Timestamp)).AlignSelf(ui.End).TextColor(widgets.Muted).FontSize(11)
				}
				m := g.Messages[0]
				app.MessageView(c.Key(msgfmt.MessageViewKey(m)), m, false)
			})
		}
		return
	}
	if app.Bubbles {
		app.bubbleGroup(c, g, inlineFooter)
		return
	}
	const (
		replyGap    = 12
		activityGap = 4
	)
	group := ui.Column(c).FillWidth().Gap(activityGap)
	hovered := group.Hovered()
	group.Children(func() {
		if g.ShowTimestamp {
			ui.Text(c, msgfmt.FormatMessageTimestamp(g.Timestamp)).AlignSelf(ui.Start).TextColor(widgets.Muted).FontSize(11).
				MarginBottom(replyGap - activityGap)
		}
		ui.Column(c.Key("runs")).FillWidth().Children(func() {
			runs := msgfmt.ActivityRuns(g.Messages)
			for i, run := range runs {
				gap := float32(0)
				if i > 0 {
					gap = replyGap
					previous := runs[i-1]
					if (previous.Activity && run.Messages[0].Role == "assistant") ||
						(run.Activity && previous.Messages[0].Role == "assistant") {
						gap = activityGap
					}
				}
				ui.Column(c.Key(msgfmt.MessageViewKey(run.Messages[0]))).FillWidth().MarginTop(gap).Children(func() {
					app.activityRunView(c, run, g.Streaming && i == len(runs)-1)
				})
			}
		})
		if g.Streaming {
			return
		}
		app.turnFilesView(c.Key("files"), g)
		if !inlineFooter {
			return
		}
		app.groupFooter(c, g, hovered)
	})
}

func (app *View) activityRowHeight() float32 {
	if app.Mobile {
		return 44
	}
	return 28
}

// groupFooter is the row under a finished reply: how long it took, what it
// changed and, on hover, its actions.
func (app *View) groupFooter(c *ui.Context, g msgfmt.MessageGroup, hovered bool) {
	ui.Row(c).AlignItems(ui.Center).Gap(8).Height(app.activityRowHeight()).Children(func() {
		elapsed := msgfmt.TurnElapsedLabel(g.Messages, false)
		if elapsed != "" {
			widgets.MutedText(c, elapsed).FontFeatures("tnum").Tooltip(msgfmt.FormatMessageTimestamp(g.Timestamp))
		}
		// A reply that lists its files counts their lines there.
		if stats := g.DiffStats; len(g.Files) == 0 && (stats.Added > 0 || stats.Deleted > 0) {
			ui.Row(c.Key("diff-stats")).Gap(4).AlignItems(ui.Center).Children(func() {
				if elapsed != "" {
					ui.Text(c, "·").TextColor(widgets.Muted).FontSize(11)
				}
				diffStatsView(c, stats, true)
			})
		}
		copied := app.isCopied(c, g.ID)
		if !app.Mobile && !hovered && !copied {
			return
		}
		app.responseActions(c.Key("actions"), g)
	})
}

// bubbleGroup shows a reply as a chat message: the avatar, then a bubble
// holding the reply with its activity folded, then the reply's footer.
func (app *View) bubbleGroup(c *ui.Context, g msgfmt.MessageGroup, inlineFooter bool) {
	row := ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Start)
	hovered := row.Hovered()
	row.Children(func() {
		if app.Avatar != nil {
			app.Avatar(c.Key("avatar"))
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			if g.ShowTimestamp {
				ui.Text(c, msgfmt.FormatMessageTimestamp(g.Timestamp)).AlignSelf(ui.Start).TextColor(widgets.Muted).FontSize(11)
			}
			// Wide enough for tables and code, so they are not cut off.
			bubble := ui.Column(c.Key("bubble")).AlignSelf(ui.Start).MaxWidthPercent(100).MinWidth(0).Background(widgets.Bubble).Radius(18).Padding(10, 14, 10, 14).Gap(6)
			bubble.Children(func() {
				runs := msgfmt.ActivityRuns(g.Messages)
				for i, run := range runs {
					app.activityRunView(c.Key(msgfmt.MessageViewKey(run.Messages[0])), run, g.Streaming && i == len(runs)-1)
				}
			})
			if g.Streaming || !inlineFooter {
				return
			}
			// The footer floats under the bubble from a row of no height, so
			// showing it on hover moves nothing and the chat stays compact.
			float := ui.Row(c.Key("footer")).Height(0)
			show := hovered || app.isCopied(c, g.ID)
			fade := widgets.HoverFade
			if show {
				fade = widgets.FadeIn
			}
			if o := float.AnimateTo("shown", map[bool]float32{false: 0, true: 1}[show], ui.Animation{Duration: fade, NonMotion: true}); o <= 0 {
				float.Invisible()
			} else if o < 1 {
				float.Opacity(o)
			}
			float.Children(func() {
				ui.Row(c).Translate(0, -2).Children(func() { app.groupFooter(c, g, true) })
			})
		})
	})
}

const copiedFeedbackTTL = 1600 * time.Millisecond

func (app *View) isCopied(c *ui.Context, id int) bool {
	if !app.Copied[id] {
		return false
	}
	if ts, ok := app.copiedAt[id]; ok {
		remaining := copiedFeedbackTTL - time.Since(ts)
		if remaining <= 0 {
			delete(app.Copied, id)
			delete(app.copiedAt, id)
			return false
		}
		c.After(remaining)
	}
	return true
}

func (app *View) responseActions(c *ui.Context, g msgfmt.MessageGroup) {
	size, gap := float32(28), float32(8)
	copyAlign, handoffAlign := ui.Center, ui.Center
	if app.Mobile {
		size, gap, copyAlign, handoffAlign = 44, 0, ui.End, ui.Start
	}
	copied := app.isCopied(c, g.ID)
	// Shown on hover, the actions fade in and out.
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(gap).Transition(widgets.CrossFade).Children(func() {
		name, tint := "copy", widgets.Muted
		if copied {
			name, tint = "check", widgets.Success
		}
		b := widgets.Quiet(c.Key("copy")).Transition(widgets.HoverColors).Size(size, size).PaddingX(6).Justify(copyAlign).Label(tr("Copy response")).Tooltip(tr("Copy response"))
		b.Children(func() {
			widgets.Icon(c, name, 15, tint).ContentTransition(ui.ContentTransition{Animation: &widgets.SpringQuick})
		})
		if b.Clicked() {
			c.WriteClipboard(msgfmt.MessageGroupText(g))
			if app.Copied == nil {
				app.Copied = map[int]bool{}
			}
			if app.copiedAt == nil {
				app.copiedAt = map[int]time.Time{}
			}
			app.Copied[g.ID] = true
			app.copiedAt[g.ID] = time.Now()
		}
		h := widgets.Quiet(c.Key("handoff")).Transition(widgets.HoverColors).Size(size, size).PaddingX(6).Justify(handoffAlign).Label(tr("Hand off to a new conversation")).Tooltip(tr("Hand off to a new conversation"))
		h.Children(func() { widgets.Icon(c, "arrow-right", 15, widgets.Muted) })
		if h.Clicked() {
			if app.OnHandoff != nil {
				app.OnHandoff()
			}
		}
	})
}

func (app *View) activityRunView(c *ui.Context, run msgfmt.ActivityRun, streaming bool) {
	if !run.Activity {
		app.MessageView(c, run.Messages[0], streaming)
		return
	}
	// A chat folds even a single step.
	if len(run.Messages) == 1 && !app.Bubbles {
		app.MessageView(c.Key(msgfmt.MessageViewKey(run.Messages[0])), run.Messages[0], streaming)
		return
	}
	summary := msgfmt.SummarizeActivities(run.Messages)
	agents := subagent.Latest(run.Messages)
	label := summary.Label
	if s := subagent.Counts(agents); s != "" {
		label += " · " + s
	}
	expanded := app.Open[-run.ID]
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		header := widgets.Quiet(c.Key("header")).Transition(widgets.HoverColors).FillWidth().Height(0).MinHeight(app.activityRowHeight()).PaddingX(0).Gap(6).
			Role(ui.RoleDisclosure).Expanded(expanded).Label(label)
		header.Children(func() {
			if summary.Running || subagent.AnyActive(agents) {
				ui.Spinner(c).FontSize(12).Shrink(0)
			}
			widgets.MutedText(c, label).MinWidth(0).Shrink(1).Wrap()
			diffStatsView(c.Key("diff-stats"), summary.DiffStats, false)
			app.Chevron(c, expanded)
		})
		if header.Clicked() {
			app.Open[-run.ID] = !expanded
			app.holdPlace()
		}
		// Collapsed activity details are not built at all.
		if expanded {
			ui.Column(c.Key("details")).FillWidth().MinWidth(0).Gap(2).
				Margin(0, 0, 0, 6).Padding(2, 0, 2, 12).BorderWidth(0, 0, 0, 1).BorderColor(widgets.Line).
				Transition(widgets.FoldReveal).Children(func() {
				for _, m := range run.Messages {
					app.MessageView(c.Key(msgfmt.MessageViewKey(m)), m, streaming)
				}
			})
		}
	})
}

func (app *View) Chevron(c *ui.Context, open bool) {
	widgets.Turn(widgets.Icon(c, "chevron-down", 14, widgets.Muted), open, 180)
}

// holdPlace keeps the message list where it is as a fold in its row opens
// or closes, so that the line clicked stays under the pointer rather than
// the list following its end as the row grows.
func (app *View) holdPlace() {
	if app.rows != nil {
		app.rows.HoldPlace()
	}
}

func (app *View) MessageView(c *ui.Context, m model.Message, streaming bool) {
	if msgfmt.IsDelegationCall(m) {
		// The service supplies the live card; parse the call only without it.
		card := model.DelegationCard{}
		if len(m.Delegations) > 0 {
			card = m.Delegations[0]
		} else {
			_, card, _ = msgfmt.DelegationCall(m)
		}
		app.delegationCall(c, m.ID, card)
		return
	}
	presented := msgfmt.Message(m)
	m.Presentation = &presented
	m.Content = presented.Content
	switch m.Role {
	case "memory":
		if app.MemoryNotice != nil {
			app.MemoryNotice(c, m.Memory)
		} else if m.Memory != nil && m.Memory.Explicit {
			ui.Text(c, tr("Miya memory changed. View it on the memory page; edit on your desktop.")).FontSize(12).TextColor(widgets.Muted)
		}
		return
	case "error":
		ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(16).Gap(10).Border(1, widgets.Line).Radius(16).Children(func() {
			widgets.Icon(c, "alert-circle", 16, widgets.WarnInk)
			ui.Text(c, msgfmt.NativeText(tr(m.Content))).Grow(1).MinWidth(0).Selectable()
			if t := app.C.ViewThread(); msgfmt.RetryableError(t, m) {
				size := float32(28)
				if app.Mobile {
					size = 44
				}
				b := widgets.Quiet(c.Key("retry-response")).Transition(widgets.HoverColors).Size(size, size).Shrink(0).PaddingX(6).Justify(ui.Center).
					Disabled(t.Busy || t.Loading).Label(tr("Retry response")).Tooltip(tr("Retry response"))
				b.Children(func() { widgets.Icon(c, "refresh", 16, widgets.Muted) })
				if b.Clicked() {
					if app.OnRetry != nil {
						app.OnRetry(appmodel.RetryRequest{ThreadID: t.ID, MessageID: m.ID})
					}
				}
			}
		})
		return
	case "user":
		m.Content = msgfmt.WithoutBotIntro(m.Content)
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			if len(m.Images) > 0 {
				ui.Row(c).FillWidth().Wrap().Justify(ui.End).Gap(8).Children(func() {
					for i, src := range m.Images {
						app.imageThumbnail(c.Key(i), src)
					}
				})
			}
			// Short prompts stay compact; long ones wrap within a bounded bubble.
			prompt := ui.Column(c).AlignSelf(ui.End).MaxWidth(560).MinWidth(0).Background(widgets.Bubble).Radius(16).Padding(14).Gap(8)
			if app.Bubbles {
				prompt.Background(widgets.UserBubble).Radius(18).Padding(10, 14, 10, 14)
			}
			if app.Mobile {
				prompt.MaxWidthPercent(100)
			}
			prompt.Children(func() {
				app.threadMessage(c, m)
			})
		})
		return
	case "assistant":
		app.assistantText(c, m, streaming && m.Status != "completed")
		return
	}
	hasDetails := strings.TrimSpace(m.Content) != "" || len(presented.Plan) > 0 || len(presented.Changes) > 0 || len(m.Agents) > 0
	expanded := hasDetails && app.Open[m.ID]
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		title := msgfmt.NativeText(presented.Title)
		if s := subagent.Summary(m.Agents); s != "" {
			title += " · " + msgfmt.NativeText(s)
		}
		var header ui.Element
		if hasDetails {
			header = widgets.Quiet(c.Key("header")).Transition(widgets.HoverColors)
		} else {
			header = ui.Row(c.Key("header")).AlignItems(ui.Center).Gap(8)
		}
		header.FillWidth().Height(28).PaddingX(0).Label(title)
		header.Children(func() {
			widgets.Icon(c, presented.Icon, 14, widgets.Muted)
			color := widgets.Muted
			if m.Status == "failed" {
				color = widgets.Failed
			}
			if m.Status == "inProgress" || m.Status == "in_progress" || subagent.AnyActive(m.Agents) {
				ui.Spinner(c).FontSize(12)
			}
			ui.Text(c, title).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(12).TextColor(color)
			if hasDetails {
				app.Chevron(c, expanded)
			}
		})
		if hasDetails && header.Clicked() {
			app.Open[m.ID] = !expanded
			app.holdPlace()
		}
		if expanded {
			ui.Column(c.Key("detail")).FillWidth().MinWidth(0).
				Margin(0, 0, 0, 6).Padding(2, 0, 2, 14).BorderWidth(0, 0, 0, 1).BorderColor(widgets.Line).
				Transition(widgets.FoldReveal).Children(func() {
				app.activityDetail(c, m, presented)
			})
		}
	})
}

func stripImagePlaceholders(s string) string {
	if strings.IndexByte(s, '[') < 0 {
		return s
	}
	return model.ImagePlaceholder.ReplaceAllString(s, "")
}

func (app *View) markdown(c *ui.Context, m model.Message, streaming bool) {
	content := stripImagePlaceholders(m.Content)
	ui.Column(c).FillWidth().MinWidth(0).Children(func() {
		if streaming {
			markdown.Stream(c, content, &app.Md)
		} else {
			markdown.View(c, content, &app.Md)
		}
	})
}

func (app *View) activityDetail(c *ui.Context, m model.Message, presentation model.MessagePresentation) {
	if len(presentation.Plan) > 0 {
		ui.Column(c).Gap(8).Padding(12).Background(widgets.Subtle).Radius(8).Children(func() {
			for i, p := range presentation.Plan {
				marker, color := "○", widgets.Muted
				if p.Status == "completed" {
					marker, color = "✓", widgets.Success
				} else if p.Status == "in_progress" || p.Status == "inProgress" {
					marker, color = "◉", widgets.Ink
				}
				ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Children(func() {
					ui.Text(c, marker).TextColor(color)
					ui.Text(c, p.Step).Grow(1).MinWidth(0).TextColor(color).FontSize(12)
				})
			}
		})
		return
	}
	if len(m.Agents) > 0 {
		ui.Column(c).FillWidth().MinWidth(0).Gap(8).Children(func() {
			subAgentList(c, m.Agents)
			// An adapter leaves the content empty when the list says it all.
			if strings.TrimSpace(m.Content) != "" {
				app.activityBody(c, presentation)
			}
		})
		return
	}
	app.activityBody(c, presentation)
}

func (app *View) activityBody(c *ui.Context, presentation model.MessagePresentation) {
	switch presentation.Format {
	case "markdown":
		markdown.View(c, presentation.Content, &app.Md)
	case "files":
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, f := range presentation.Changes {
				ui.Column(c.Key(i)).Gap(6).Children(func() {
					ui.Text(c, f.Path).FontSize(12).Selectable()
					diffView(c, f.Diff)
				})
			}
		})
	case "diff":
		diffView(c, presentation.Content)
	default:
		ui.Column(c).FillWidth().MinWidth(0).Background(widgets.CodeBg).Border(1, widgets.CodeBorder).Radius(8).Padding(11, 13).Children(func() {
			ui.Text(c, msgfmt.NativeText(presentation.Content)).Font(widgets.MonoFont).FontSize(12).LineHeight(1.5).TextColor(widgets.CodeInk).Selectable()
		})
	}
}

func (app *View) listPadding() float32 {
	if app.Mobile {
		return 16
	}
	return 28
}

func (app *View) ThreadInput(c *ui.Context, state *InlineThreadInput, raw, owner, label, placeholder string, size, width float32, minLines, maxLines int, changed func(string)) ui.Element {
	notify := func(text string) { changed(text); c.Invalidate() }
	state.Style, state.Title = MentionStyle(c, size), app.ReferenceTitle
	if state.Owner != owner {
		state.Doc, state.Raw, state.Owner = nil, "", owner
	}
	state.Moved = false
	if state.Doc != nil && state.Raw == raw && InlineThreadRaw(state.Doc.Text()) == raw {
		a, z := state.Doc.Selection()
		state.Moved = a != state.anchor || z != state.caret
	}
	state.Sync(raw, notify)
	// Drawing colors follow the appearance without changing the undo history.
	for _, run := range state.Doc.Text().Runs(0, state.Doc.Text().Len()) {
		if a := run.Attributes.Attachment; a != nil {
			if run.Attributes.Tag == ComposerCommandTag {
				fresh := state.Style.commandAttachment(a.Name)
				a.Draw, a.Width, a.Height = fresh.Draw, fresh.Width, fresh.Height
				continue
			}
			ref, ok := model.ParseThreadURL(a.URL)
			if ok {
				fresh := state.Style.attachment(ref, a.Name)
				a.Draw, a.Width, a.Height = fresh.Draw, fresh.Width, fresh.Height
			}
		}
	}
	services := c.Services()
	paste := func() {
		// File managers and image sources may also offer plain text. Read
		// attachment formats first, before falling back to that text.
		clipboard := services.ReadClipboardData(transfer.FileList, transfer.URIList, transfer.PNG, transfer.Text)
		if !app.Mobile && app.PasteAttachments != nil && app.PasteAttachments(clipboard) {
			services.Invalidate()
			return
		}
		if text, err := clipboard.Read(transfer.Text); err == nil && len(text) > 0 {
			state.insert(string(text))
		}
	}
	copySelection := func(cut bool) {
		a, z := state.Doc.Selection()
		if a == z {
			return
		}
		start, end := min(a, z), max(a, z)
		services.WriteClipboard(InlineThreadRaw(state.Doc.Text().Slice(start, end)))
		if cut {
			state.Doc.Edit(func(e *richtext.Edit) { e.ReplaceString(start, end, "", richtext.Attributes{}); e.Select(start, start) })
		}
	}
	var in ui.Element
	contextMenu := func(menu *ui.Menu) {
		a, z := state.Doc.Selection()
		selection := state.Doc.Text().Slice(min(a, z), max(a, z))
		mentions := model.ThreadMentions(InlineThreadRaw(selection))
		if menu.Item(tr("Copy session link")).Disabled(len(mentions) != 1).Chosen() && len(mentions) == 1 {
			services.WriteClipboard(mentions[0].Ref.URL())
			in.Focus()
		}
		if menu.Item(tr("Copy")).Disabled(a == z).Chosen() {
			copySelection(false)
			in.Focus()
		}
		if menu.Item(tr("Cut")).Disabled(a == z).Chosen() {
			copySelection(true)
			in.Focus()
		}
		if menu.Item(tr("Paste")).Chosen() {
			paste()
			in.Focus()
		}
		if menu.Item(tr("Paste as conversation reference")).Chosen() {
			in.Focus()
			if data, err := services.ReadClipboardData(transfer.Text).Read(transfer.Text); err == nil {
				if ref, ok := model.ParseThreadURL(strings.TrimSpace(string(data))); ok {
					state.insert(model.ReferenceText(ref, app.ReferenceTitle(ref)))
				} else {
					if app.SetNotice != nil {
						app.SetNotice(tr("No valid session link in the clipboard"))
					}
				}
			}
		}
		if menu.Item(tr("Select all")).Chosen() {
			state.Doc.SetSelection(0, state.Doc.Text().Len())
			in.Focus()
		}
	}
	in = richtext.EditorBase(c, state.Doc, richtext.EditorOptions{
		OnInput: state.InputHook,
		Label:   label, Placeholder: placeholder, NoMarkdown: true, Font: state.Style.Font,
		OnPaste: func() bool { paste(); return true }, Menu: contextMenu,
		OnCopy:   func(cut bool) bool { copySelection(cut); return true },
		TagStyle: func(_ string, span *ui.Span) { span.ObjectDescent = size * 0.25 },
	}).FillWidth().MinWidth(0).FocusRing(false).KeyboardDismiss(ui.KeyboardDismissInteractive)
	// Reserve holds only before editing. Once focused, the native text proxy
	// owns touches so caret placement, selection and the paste menu keep working.
	if state.InputHook != nil && !in.Focused() {
		in.TouchSelection()
	}
	state.EditMenu = contextMenu
	if measured := in.Bounds().W; measured > 0 {
		width = measured
	}
	spans := InlineThreadSpans(state.Doc.Text(), size)
	_, height := ui.ShapeRichText(spans, state.Style.Font, max(1, width)).Size()
	lineHeight := size * 1.6
	height = max(float32(minLines)*lineHeight, min(float32(maxLines)*lineHeight, height))
	in.Height(height)
	if in.Shortcut(ui.Cmd, ui.KeyC) {
		copySelection(false)
	}
	if in.Shortcut(ui.Cmd, ui.KeyX) {
		copySelection(true)
	}

	state.Sync(state.Raw, notify)
	state.anchor, state.caret = state.Doc.Selection()
	return in
}

func (app *View) ThreadReferenceContent(text string) (string, []threadTag) {
	own, _ := model.SplitReferenceContext(text)
	seen := map[model.ThreadRef]bool{}
	var tags []threadTag
	for _, m := range model.ThreadMentions(own) {
		if seen[m.Ref] {
			continue
		}
		seen[m.Ref] = true
		title := strings.TrimSpace(m.Title)
		if title == "" {
			title = app.ReferenceTitle(m.Ref)
		}
		tags = append(tags, threadTag{Ref: m.Ref, Title: title})
	}
	return own, tags
}

func (app *View) threadMessage(c *ui.Context, message model.Message) {
	if message.Role == "user" {
		message.Content = msgfmt.WithoutBotIntro(msgfmt.Message(message).Content)
	}
	content, tags := app.ThreadReferenceContent(message.Content)
	if len(tags) == 0 {
		message.Content = content
		app.markdown(c, message, false)
		return
	}
	box := ui.Column(c).MinWidth(0)
	options := ui.Local(box, "thread-markdown", func() markdown.Options { return markdown.Options{} })
	options.OnLink, options.LoadImage, options.Theme = app.Md.OnLink, app.Md.LoadImage, app.Md.Theme
	options.LinkMenu, options.CodeLink, options.Menu = app.Md.LinkMenu, app.Md.CodeLink, app.Md.Menu
	options.Block = func(c *ui.Context, doc *parser.Document, index int) bool {
		if doc.Block(index).Kind != parser.Paragraph {
			return false
		}
		raw := strings.TrimSuffix(doc.Lines(index), "\n")
		mentions := model.ThreadMentions(raw)
		if len(mentions) == 0 {
			return false
		}
		var b strings.Builder
		end := 0
		for i, m := range mentions {
			b.WriteString(raw[end:m.Start])
			fmt.Fprintf(&b, "\ue000%d\ue001", i)
			end = m.End
		}
		b.WriteString(raw[end:])
		style := MentionStyle(c, c.Theme().FontSize)
		type piece struct {
			span        ui.Span
			link, label string
		}
		var pieces []piece
		text := richtext.ParseMarkdown(b.String())
		for _, run := range text.Runs(0, text.Len()) {
			a := run.Attributes
			dest := a.Link
			base := ui.Span{Text: run.Text, Weight: a.Weight, Italic: a.Italic, Underline: a.Underline, Strikethrough: a.Strikethrough}
			if a.Code {
				base.Font = widgets.MonoFont
				base.Background = c.Theme().Text.Alpha(.06)
				base.Radius = 4
				if dest == "" && options.CodeLink != nil {
					if link, ok := options.CodeLink(run.Text); ok {
						dest = link
						base.Underline = true
					}
				}
			}
			end := 0
			for _, match := range mentionPlaceholder.FindAllStringSubmatchIndex(run.Text, -1) {
				i, _ := strconv.Atoi(run.Text[match[2]:match[3]])
				if i >= len(mentions) {
					continue
				}
				before := base
				before.Text = run.Text[end:match[0]]
				title := mentions[i].Title
				pieces = append(pieces, piece{span: before, link: dest, label: before.Text}, piece{
					span: ui.Span{Text: " @ " + textutil.ClipRunes(strings.Join(strings.Fields(title), " "), 22) + " ", Weight: 500, Color: style.ink, Background: style.background, Radius: 5},
					link: mentions[i].Ref.URL(), label: title,
				})
				end = match[1]
			}
			base.Text = run.Text[end:]
			pieces = append(pieces, piece{span: base, link: dest, label: base.Text})
		}
		ui.RichText(c).MinWidth(0).FontSize(c.Theme().FontSize).LineHeight(1.7).Selectable().Children(func() {
			for i, part := range pieces {
				if part.span.Text == "" {
					continue
				}
				if part.link == "" {
					ui.RichText(c, part.span)
					continue
				}
				link := ui.Link(c.Key(i), "", "").Label(part.label)
				link.Children(func() { ui.RichText(c, part.span) })
				if app.Md.LinkMenu != nil {
					link.ContextMenu(func(m *ui.Menu) { app.Md.LinkMenu(m, part.link) })
				}
				if link.Clicked() && app.Md.OnLink != nil {
					app.Md.OnLink(part.link)
				}
			}
		})
		return true
	}
	box.Children(func() { markdown.View(c, strings.TrimRight(content, "\n"), options) })
}
