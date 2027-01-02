package view

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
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
	"miya/internal/widgets"
)

// Host is the state a conversation renderer reads. It owns no agent or desktop state.
type Host interface {
	ViewThread() model.Thread
	ViewRevision() int
	ViewApprovals() []interaction.Request
	ViewSelectThread(model.Thread)
}

// ListHandle wraps the retained 1.0 ui.List element and scroll state for a
// conversation so callers outside the list can scroll to rows, read the
// visible range, and preserve scroll position across fold toggles.
type ListHandle struct {
	el             *ui.ListElement[any, any]
	scroll         *ui.ScrollState
	viewportHeight func() float32
	followEnd      bool
	pending        bool
	scrollRow      int
	scrollAl       mygostyle.Alignment
	scrollEnd      bool
	rev            *ui.Signal[uint64]
}

func newListHandle() *ListHandle {
	return &ListHandle{followEnd: true, rev: ui.NewSignal[uint64](0)}
}

func (h *ListHandle) bind(el *ui.ListElement[any, any], scroll *ui.ScrollState) {
	h.el = el
	h.scroll = scroll
	if h.pending && el != nil && el.Valid() {
		h.pending = false
		if h.scrollEnd {
			el.ScrollToEnd()
		} else {
			el.ScrollTo(h.scrollRow, h.scrollAl)
		}
	}
}

func (h *ListHandle) Visible() (first, last int) {
	if h == nil || h.el == nil || !h.el.Valid() {
		return 0, 0
	}
	return h.el.Visible()
}

func (h *ListHandle) AtEnd() bool {
	if h == nil || h.el == nil || !h.el.Valid() {
		return true
	}
	return h.el.AtEnd()
}

func (h *ListHandle) ScrollTo(i int, align mygostyle.Alignment) {
	if h == nil {
		return
	}
	if h.el != nil && h.el.Valid() {
		h.el.ScrollTo(i, align)
		return
	}
	h.pending, h.scrollEnd, h.scrollRow, h.scrollAl = true, false, i, align
}

func (h *ListHandle) ScrollToEnd() {
	if h == nil {
		return
	}
	if h.el != nil && h.el.Valid() {
		h.el.ScrollToEnd()
		return
	}
	h.pending, h.scrollEnd = true, true
}

func (h *ListHandle) HoldPlace() {
	if h != nil && h.el != nil && h.el.Valid() {
		h.el.HoldPlace()
	}
}

// View owns presentation state shared by desktop and phone.
type View struct {
	// IMName is non-empty only for a bot home. The conversation and
	// its streaming, selection and approval state stay in the same view.
	IMName func() string
	// IMAvatar resolves a bot's configured avatar token by display name.
	IMAvatar            func(name string) (avatar string, builtin bool)
	Pages               *AgentPages
	C                   Host
	Theme               *ui.Theme
	Md                  markdown.Options
	Mobile              bool
	ImagePreview        func(string) func() ui.ImageSource
	CopyImage           func(*ui.Context, string, ui.ImageSource)
	ReferenceThread     func(model.ThreadRef) (model.Thread, bool)
	ResolveTitle        func(model.ThreadRef) string
	OnRetry             func(appmodel.RetryRequest)
	OnPrompt            func(string)
	OnHandoff           func()
	RevealFile          func(string)
	OpenFileInGit       func(string)
	WorkingAccessory    func()
	DesktopAccessory    func(model.Thread)
	UserGroup           func(msgfmt.MessageGroup)
	MemoryNotice        func(*model.MemoryNotice)
	OnConversationPaint func(*ui.Context, model.Thread, *ListHandle)
	OnCloseFind         func()
	find                *conversationFind
	pendingFindThread   int
	pendingFindQuery    string
	PasteAttachments    func(transfer.Data) bool
	SetNotice           func(string)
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
	openUIHooked      bool
	assistantMd       markdown.Options
	// autoTranslating counts the automatic translations under way.
	autoTranslating int
	Lists           map[int]*ListHandle
	Groups          GroupCache
	Copied, Open    map[int]bool
	copiedAt        map[int]time.Time
	// BottomInset is the height of what floats over the bottom of the
	// messages, as the phone's composer: the list scrolls under it and
	// keeps that much room after its last message. The rows under the list
	// (Latest, background tasks, the turn's status) are then left for
	// Footer to build in the floating bar.
	BottomInset     float32
	footer          *func()
	footerRev       *ui.Signal[uint64]
	previewThread   int
	previewImage    ui.ImageSource
	previewImageSig *ui.Signal[ui.ImageSource]
	previewZoomSig  *ui.Signal[mobileui.Zoom]
	// jumpTask is the task whose call card a receipt asked to show.
	jumpTaskSig *ui.Signal[string]
	// filesOpen are the replies whose changed files show, by group ID, and
	// the files whose diff shows, by group ID and path.
	filesOpen      map[string]bool
	imActivityOpen map[int]bool
	// planOpen overrides the default open state of a group's hoisted plan.
	planOpen map[int]bool
	// failedOnly records which expanded activity runs filter to failed items.
	failedOnly map[int]bool
	// subGroupOpen records which secondary exploration groups are expanded.
	subGroupOpen map[int]bool
	// revealReply are the conversations to open at the start of their
	// latest reply, rather than at their end, once it shows.
	revealReply map[int]bool
	// shownThread is the conversation MessageList showed last.
	shownThread int

	openRev      *ui.Signal[uint64]
	copiedRev    *ui.Signal[uint64]
	translateRev *ui.Signal[uint64]
	liveTick     *ui.Signal[uint64]
}

func (app *View) sigOpenRev() *ui.Signal[uint64] {
	if app.openRev == nil {
		app.openRev = ui.NewSignal[uint64](0)
	}
	return app.openRev
}

func (app *View) sigCopiedRev() *ui.Signal[uint64] {
	if app.copiedRev == nil {
		app.copiedRev = ui.NewSignal[uint64](0)
	}
	return app.copiedRev
}

func (app *View) sigTranslateRev() *ui.Signal[uint64] {
	if app.translateRev == nil {
		app.translateRev = ui.NewSignal[uint64](0)
	}
	return app.translateRev
}

func (app *View) sigFooterRev() *ui.Signal[uint64] {
	if app.footerRev == nil {
		app.footerRev = ui.NewSignal[uint64](0)
	}
	return app.footerRev
}

func (app *View) sigPreviewImage() *ui.Signal[ui.ImageSource] {
	if app.previewImageSig == nil {
		app.previewImageSig = ui.NewSignalFunc[ui.ImageSource](app.previewImage, nil)
	}
	return app.previewImageSig
}

func (app *View) sigPreviewZoom() *ui.Signal[mobileui.Zoom] {
	if app.previewZoomSig == nil {
		app.previewZoomSig = ui.NewSignal(mobileui.Zoom{})
	}
	return app.previewZoomSig
}

func (app *View) sigJumpTask() *ui.Signal[string] {
	if app.jumpTaskSig == nil {
		app.jumpTaskSig = ui.NewSignal("")
	}
	return app.jumpTaskSig
}

func (app *View) setPreviewImage(img ui.ImageSource) {
	app.previewImage = img
	app.sigPreviewZoom().Set(mobileui.Zoom{})
	app.sigPreviewImage().Set(img)
}

func (app *View) bumpOpen() {
	app.sigOpenRev().Update(func(v uint64) uint64 { return v + 1 })
}

func (app *View) bumpCopied() {
	app.sigCopiedRev().Update(func(v uint64) uint64 { return v + 1 })
}

func (app *View) bumpTranslate() {
	app.sigTranslateRev().Update(func(v uint64) uint64 { return v + 1 })
}

func (app *View) isOpen(id int) bool {
	_ = app.sigOpenRev().Get()
	return app.Open[id]
}

func (app *View) setOpen(id int, open bool) {
	if app.Open == nil {
		app.Open = map[int]bool{}
	}
	if app.Open[id] == open {
		return
	}
	app.Open[id] = open
	app.bumpOpen()
}

func (app *View) toggleOpen(id int) {
	app.setOpen(id, !app.Open[id])
}

func (app *View) isFileOpen(key string) bool {
	_ = app.sigOpenRev().Get()
	return app.filesOpen[key]
}

func (app *View) toggleFileOpen(key string) {
	if app.filesOpen == nil {
		app.filesOpen = map[string]bool{}
	}
	app.filesOpen[key] = !app.filesOpen[key]
	app.bumpOpen()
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
	ui.Dynamic(func() {
		_ = app.sigFooterRev().Get()
		if f := app.footer; f != nil {
			(*f)()
		}
	})
}

func NewConversationView(host Host) *View {
	return &View{C: host, Theme: widgets.AppTheme(), Lists: map[int]*ListHandle{}, Copied: map[int]bool{}, Open: map[int]bool{}}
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

func (app *View) ListFor(id int) *ListHandle {
	if app.Lists == nil {
		app.Lists = map[int]*ListHandle{}
	}
	if s := app.Lists[id]; s != nil {
		return s
	}
	s := newListHandle()
	app.Lists[id] = s
	return s
}

func (app *View) MessageList(getThread func() model.Thread) {
	inset := app.BottomInset
	app.messageList(getThread, inset > 0, func() float32 { return inset }, false, 0)
}

// MessageListCompact renders the active thread's message list with compact
// horizontal padding suitable for tiled multi-pane layouts.
func (app *View) MessageListCompact(getThread func() model.Thread) {
	inset := app.BottomInset
	app.messageList(getThread, inset > 0, func() float32 { return inset }, false, 14)
}

// MessageListIsolated renders a secondary pane's live thread without touching
// the active conversation's GroupCache, find bar, or read-receipt hooks.
func (app *View) MessageListIsolated(getThread func() model.Thread) {
	app.messageList(getThread, false, func() float32 { return 0 }, true, 14)
}

// MessageListWithOverlay reserves room for a floating composer whose height
// follows its content. Footer renders the list's controls in that composer.
func (app *View) MessageListWithOverlay(getThread func() model.Thread, inset func() float32) {
	app.messageList(getThread, true, inset, false, 0)
}

func (app *View) messageList(getThread func() model.Thread, floating bool, inset func() float32, isolated bool, padOverride float32) {
	c := ui.Current()
	threadID := ui.NewMemo(func() int { return getThread().ID })
	// One workspace lookup for the whole list. Streaming text never changes
	// the sender, so the rich text and its selection stay mounted.
	sender := ui.NewMemo(func() string {
		if isolated {
			return ""
		}
		return app.imName()
	})
	if !isolated {
		ui.Watch(threadID.Get, func(tid, _ int) {
			if app.previewThread != tid {
				app.previewThread = tid
				if app.previewImage != nil {
					app.setPreviewImage(nil)
				}
			}
		})
	}

	ui.Dynamic(func() {
		tid := threadID.Get()
		name := sender.Get()
		fontKey := app.desktopFontSizeKey()
		var state *ListHandle
		var fresh bool
		var localGroups GroupCache
		cache := &app.Groups
		if isolated {
			state = newListHandle()
			fresh = true
			cache = &localGroups
		} else {
			state = app.ListFor(tid)
			fresh = app.shownThread != tid
			app.shownThread = tid
		}

		groupsSnap := ui.NewMemoFunc(func() groupsSnapshot {
			if im := name != ""; im != cache.im {
				*cache = GroupCache{im: im, version: cache.version}
			}
			t := getThread()
			hintRev, dirtyFrom := -1, 0
			if !isolated {
				hintRev, dirtyFrom = hostDirtyHint(app.C)
			}
			return cache.snapshotOf(t, app.C.ViewRevision(), hintRev, dirtyFrom)
		}, func(a, b groupsSnapshot) bool {
			return a.version == b.version
		})
		getGroups := func() []msgfmt.MessageGroup { return groupsSnap.Get().groups }
		peekGroups := func() []msgfmt.MessageGroup { return groupsSnap.Peek().groups }
		if !isolated && app.OnCloseFind != nil {
			app.conversationFindBar(state, getGroups)
		}

		pad := app.listPadding()
		if padOverride > 0 {
			pad = padOverride
		}
		padding := mygostyle.Dynamic(func() mygostyle.Attr {
			return mygostyle.Padding(pad, pad, pad+inset(), pad)
		})

		// Tick once a second while a turn is busy so elapsed time counts up.
		busyTick := ui.NewSignal[uint64](0)
		var busyCancel func()
		ui.Watch(func() bool { return getThread().Busy }, func(busy, _ bool) {
			if busyCancel != nil {
				busyCancel()
				busyCancel = nil
			}
			if !busy {
				return
			}
			var arm func()
			arm = func() {
				busyCancel = c.After(time.Second, func() {
					busyTick.Update(func(v uint64) uint64 { return v + 1 })
					app.sigLiveTick().Update(func(v uint64) uint64 { return v + 1 })
					if getThread().Busy {
						arm()
					}
				})
			}
			arm()
		})
		ui.OnCleanup(func() {
			if busyCancel != nil {
				busyCancel()
			}
		})

		// Handle revealDelegation when a receipt clicks a delegated call.
		if !isolated {
			ui.Watch(app.sigJumpTask().Get, func(id, _ string) {
				if id == "" {
					return
				}
				app.sigJumpTask().Set("")
				app.revealDelegation(state, peekGroups(), id)
			})
		}

		// Reveal latest reply when requested and history finishes loading.
		if !isolated {
			ui.Watch(func() [3]int {
				t := getThread()
				groups := getGroups()
				ready := 0
				if app.revealReply[tid] && t.HistoryLoaded && !t.Loading && !t.Busy && len(groups) > 0 {
					ready = 1
				}
				return [3]int{tid, ready, len(groups)}
			}, func(v, _ [3]int) {
				if v[1] == 1 {
					delete(app.revealReply, tid)
					if i := latestReply(peekGroups()); i >= 0 {
						state.ScrollTo(i, mygostyle.Start)
					}
				}
			})
		}

		var listEl *ui.ListElement[any, any]
		ui.Column().Key(fmt.Sprintf("%d:%.0f", tid, fontKey)).Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Width(mygostyle.Fill)).Children(func() {
			messages := ui.Column().Key("messages").Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Width(mygostyle.Fill))
			size := messages.Size()
			state.viewportHeight = func() float32 { return size.Get().Height - inset() }
			messages.Children(func() {
				listEl = app.messageRows(getThread, state, getGroups, name, padding, fresh)
				ui.Show(func() bool { return len(getGroups()) == 0 }, func() {
					ui.Column().Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0)).Children(func() {
						ui.Dynamic(func() {
							t := getThread()
							if len(t.Messages) == 0 && !t.Loading && t.Status != "" && !t.Busy {
								ui.Column().Style(mygostyle.Align(mygostyle.Center), mygostyle.Gap(8), mygostyle.Margin(mygostyle.AutoMargin)).Children(func() {
									widgets.MutedText(tr("Unable to load conversation"))
									widgets.MutedText(t.Status)
									widgets.Quiet().Key("retry").Style(widgets.HoverColors).Children(func() { widgets.MutedText(tr("Retry")) }).OnClick(func() {
										app.C.ViewSelectThread(app.C.ViewThread())
									})
								})
							} else if t.Loading && len(t.Messages) == 0 {
								ui.Row().Style(mygostyle.Gap(8), mygostyle.Margin(mygostyle.AutoMargin)).Children(func() {
									ui.Spinner()
									widgets.MutedText(tr("Loading conversation…"))
								})
							} else if len(t.Messages) > 0 {
								widgets.MutedText(tr("No visible messages (reasoning-only or unsupported items)")).Style(mygostyle.Margin(mygostyle.AutoMargin))
							}
						})
					})
				})
			})
		})

		scrollSt := widgets.ScrollbarsWhileScrolling(listEl.Element)
		state.bind(listEl, scrollSt)
		if fresh {
			// Enable follow/move animations after the opening frame so the initial
			// appearance of a conversation never glides rows from elsewhere.
			c.After(0, func() {
				if listEl.Valid() {
					listEl.FollowAnimation(widgets.SpringSmooth).MoveAnimation(widgets.SpringSmooth)
				}
			})
		}

		// Scrolling back down only needs to get close to the bottom to resume
		// following. An upward scroll can still stop anywhere.
		var lastY, lastMaxY float32
		const followEndDistance = 48
		ui.Watch(func() [2]float32 {
			return [2]float32{scrollSt.Y(), scrollSt.MaxY()}
		}, func(pos, _ [2]float32) {
			y, maxY := pos[0], pos[1]
			remaining := maxY - y
			prevRemaining := lastMaxY - lastY
			towardEnd := maxY > 0 && lastMaxY > 0 && y > lastY && remaining < prevRemaining
			lastY, lastMaxY = y, maxY
			if state.followEnd && towardEnd && remaining > 0 && remaining <= followEndDistance {
				listEl.ScrollToEnd()
			}
		})

		if app.Mobile {
			// Claim whitespace before the drawer's Draggable ancestor, but keep
			// child buttons as the innermost click targets.
			listEl.OnClick(func() {})
		}

		if !isolated && app.OnConversationPaint != nil && !app.Mobile {
			ui.Watch(func() int64 { return getThread().CompletedAtMs }, func(_, _ int64) {
				listEl.Repaint()
			})
			listEl.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
				app.OnConversationPaint(c, ui.Untrack(getThread), state)
			})
		}

		footer := func() {
			// Latest jump button floats over the bottom of the list from a row of
			// zero height, fading in when away from the end.
			ui.Show(func() bool { return len(getGroups()) > 0 }, func() {
				// On phones the button overlaps the last line. Remove it as
				// soon as only the list's bottom padding is out of view.
				visible := func() bool {
					return !listEl.AtEnd() && scrollSt.MaxY()-scrollSt.Y() > pad
				}
				fade := widgets.PaneFadeIn
				if !app.Mobile {
					shown := ui.AnimateTo(func() float32 {
						if listEl.AtEnd() {
							return 0
						}
						return 1
					}, ui.Animation{Duration: widgets.FadeIn, NonMotion: true})
					visible = func() bool { return shown.Get() > 0 }
					fade = ui.LiveOpacity(shown.Get)
				}
				ui.Show(visible, func() {
					rowJustify := mygostyle.Justify(mygostyle.Center)
					rowPad := mygostyle.Padding(0)
					if app.Mobile {
						rowJustify = mygostyle.Justify(mygostyle.End)
						rowPad = mygostyle.Padding(0, 16, 0, 0)
					}
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(0), rowJustify, rowPad, fade).Children(func() {
						ui.Row().Style(ui.Transforms([]mygostyle.Transform{{YPercent: -100}, {Y: -8}})).Children(func() {
							jumpBg := widgets.Canvas
							if app.Mobile && app.isDarkTheme() {
								jumpBg = widgets.Bubble
							}
							jump := widgets.Quiet().Key("latest").Label(tr("↓ Latest")).Style(
								widgets.HoverColors,
								mygostyle.Background(jumpBg),
								mygostyle.BorderWidth(0.5),
								mygostyle.BorderColor(widgets.Line),
								mygostyle.Radius(18),
								mygostyle.Shadow(mygostyle.BoxShadow{Y: 2, Blur: 10, Color: widgets.Shadow}),
							)
							if app.Mobile {
								// Keep the keyboard and button in place until release.
								// A small finger drift inside the button still counts as a tap.
								jump.KeepFocus().TouchPointer().Style(
									mygostyle.Width(44), mygostyle.Height(44),
									mygostyle.Padding(0), mygostyle.Radius(22),
									mygostyle.Justify(mygostyle.Center),
								)
								jump.Children(func() { widgets.Icon("chevron-down", 20, widgets.Ink) })
							} else {
								jump.Children(func() { widgets.MutedText(tr("↓ Latest")) })
							}
							jump.OnClick(func() {
								if listEl.Valid() {
									listEl.ScrollToEnd()
									return
								}
								state.ScrollToEnd()
							})
						})
					})
				})
			})
			// Background tasks banner.
			type backgroundTasksKey struct {
				count   int
				summary string
				tooltip string
			}
			ui.DynamicOn(func() backgroundTasksKey {
				t := getThread()
				if len(t.BackgroundTasks) == 0 || t.Busy {
					return backgroundTasksKey{}
				}
				names := make([]string, 0, len(t.BackgroundTasks))
				for _, task := range t.BackgroundTasks {
					names = append(names, textutil.ClipRunes(strings.Join(strings.Fields(task.Description), " "), 100))
				}
				return backgroundTasksKey{
					count:   len(t.BackgroundTasks),
					summary: strings.Join(names, " · "),
					tooltip: strings.Join(names, "\n"),
				}
			}, func(k backgroundTasksKey) {
				if k.count == 0 {
					return
				}
				ui.Row().Key("background-tasks").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Justify(mygostyle.Center), mygostyle.Padding(4, app.listPadding())).Children(func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxWidth(app.ContentWidth()), mygostyle.Gap(4)).Children(func() {
						widgets.WorkingLabel("clock", fmt.Sprintf(tr("Background tasks running (%d) · Waiting for results"), k.count))
						ui.Text(k.summary).Style(mygostyle.FontSize(12), mygostyle.TextColor(widgets.Muted), mygostyle.MaxLines(2)).Tooltip(k.tooltip)
					})
				})
			})
			// Turn status row. Keep the row and its trailing accessory mounted
			// across 1-second ticks and streaming updates so popovers anchored
			// to the accessory never unmount and flicker.
			turnStatusVisible := func() bool {
				t := getThread()
				groups := getGroups()
				status, completedGroup := turnFooterStatus(t, groups, name != "")
				return status != "" || completedGroup >= 0
			}
			turnHint := func() (phoneHint string, desktopHint bool) {
				_ = busyTick.Get()
				t := getThread()
				if !t.Busy {
					return "", false
				}
				if msgfmt.ThreadReconnectLabel(t) != "" {
					return "", msgfmt.ThreadReconnectDetail(t) != ""
				}
				status, _ := turnFooterStatus(t, getGroups(), name != "")
				if status == "" {
					return "", false
				}
				if hint := appmodel.StalledHint(t, len(app.C.ViewApprovals()) > 0, time.Now()); hint != "" {
					if app.Mobile {
						return hint, false
					}
					return "", true
				}
				return "", false
			}
			ui.Show(turnStatusVisible, func() {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Justify(mygostyle.Center), mygostyle.Padding(0, app.listPadding())).Children(func() {
					height := app.activityRowHeight()
					rowGap := float32(8)
					if app.Mobile {
						rowGap = 5
					}
					row := ui.Row().Key(fmt.Sprint("turn-status:", tid)).Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxWidth(app.ContentWidth()), mygostyle.MinHeight(height), mygostyle.Gap(rowGap), mygostyle.Align(mygostyle.Center))
					row.Children(func() {
						type statusMode uint8
						const (
							statusNone statusMode = iota
							statusReconnecting
							statusWorking
							statusDone
						)
						ui.DynamicOn(func() statusMode {
							t := getThread()
							if t.Busy && msgfmt.ThreadReconnectLabel(t) != "" {
								return statusReconnecting
							}
							status, _ := turnFooterStatus(t, getGroups(), name != "")
							if status == "" {
								return statusNone
							}
							if t.Busy {
								return statusWorking
							}
							return statusDone
						}, func(mode statusMode) {
							switch mode {
							case statusReconnecting:
								reconnectRow := ui.Row().Key("reconnecting").Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), widgets.SwapFade)
								reconnectRow.Style(mygostyle.Dynamic(func() mygostyle.Attr {
									if msgfmt.ThreadReconnectDetail(getThread()) != "" {
										return mygostyle.Of(mygostyle.Grow(1), mygostyle.MinWidth(0))
									}
									return mygostyle.Attr{}
								}))
								reconnectRow.Label(func() string {
									_ = busyTick.Get()
									t := getThread()
									accessLabel := msgfmt.ThreadReconnectLabel(t)
									if timing := msgfmt.ThreadReconnectTiming(t, time.Now()); timing != "" {
										accessLabel += " · " + timing
									}
									if detail := msgfmt.ThreadReconnectDetail(t); detail != "" {
										accessLabel += " · " + detail
									}
									return accessLabel
								})
								reconnectRow.Children(func() {
									ui.Dynamic(func() {
										_ = busyTick.Get()
										t := getThread()
										label := msgfmt.ThreadReconnectLabel(t)
										timing := msgfmt.ThreadReconnectTiming(t, time.Now())
										detail := msgfmt.ThreadReconnectDetail(t)
										ui.Spinner().Style(mygostyle.FontSize(13), mygostyle.TextColor(widgets.WarnInk))
										ui.Text(label).Style(mygostyle.NoShrink(true), mygostyle.SingleLine(true), mygostyle.FontSize(12), mygostyle.TextColor(widgets.WarnInk)).Tooltip(t.Status)
										if timing != "" {
											ui.Text("· "+timing).Style(mygostyle.NoShrink(true), mygostyle.SingleLine(true), mygostyle.FontSize(12), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(widgets.WarnInk)).Tooltip(t.Status)
										}
										if detail != "" {
											ui.Text("· "+detail).Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"), mygostyle.FontSize(12), mygostyle.TextColor(widgets.Muted)).Tooltip(t.Status)
										}
									})
								})
							case statusWorking:
								statusText := func() string {
									_ = busyTick.Get()
									status, _ := turnFooterStatus(getThread(), getGroups(), name != "")
									return status
								}
								label := widgets.RunningLabel(statusText).Key("working").Style(mygostyle.MinWidth(0), mygostyle.Shrink(1), widgets.SwapFade)
								if name == "" {
									label.Tooltip(tr("Average output speed for this turn, including wait time."))
								}
								if !app.Mobile {
									ui.Dynamic(func() {
										_ = busyTick.Get()
										t := getThread()
										if hint := appmodel.StalledHint(t, len(app.C.ViewApprovals()) > 0, time.Now()); t.Busy && hint != "" {
											ui.Text("· "+hint).Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.FontSize(12), mygostyle.TextColor(widgets.WarnInk))
										}
									})
								}
							case statusDone:
								statusText := func() string {
									status, _ := turnFooterStatus(getThread(), getGroups(), name != "")
									return status
								}
								label := widgets.WorkingLabel("clock", statusText).Key("done").Style(mygostyle.MinWidth(0), mygostyle.Shrink(1), widgets.SwapFade)
								label.Tooltip(func() string {
									groups := getGroups()
									_, completedGroup := turnFooterStatus(getThread(), groups, name != "")
									if completedGroup >= 0 {
										return msgfmt.FormatMessageTimestamp(groups[completedGroup].Timestamp)
									}
									return ""
								})
							}
						})
						ui.DynamicOn(func() model.DiffLineStats {
							t := getThread()
							groups := getGroups()
							_, completedGroup := turnFooterStatus(t, groups, name != "")
							if completedGroup < 0 || len(groups[completedGroup].Files) > 0 {
								return model.DiffLineStats{}
							}
							return groups[completedGroup].DiffStats
						}, func(stats model.DiffLineStats) {
							diffStatsView(stats, true)
						})
						type actionsKey struct {
							show    bool
							groupID int
						}
						ui.DynamicOn(func() actionsKey {
							t := getThread()
							groups := getGroups()
							_, completedGroup := turnFooterStatus(t, groups, name != "")
							if completedGroup < 0 {
								return actionsKey{}
							}
							return actionsKey{show: true, groupID: groups[completedGroup].ID}
						}, func(k actionsKey) {
							if !k.show {
								return
							}
							app.responseActions(msgfmt.MessageGroup{ID: k.groupID}, func() string {
								groups := peekGroups()
								_, completedGroup := turnFooterStatus(ui.Untrack(getThread), groups, name != "")
								if completedGroup < 0 || completedGroup >= len(groups) {
									return ""
								}
								return msgfmt.ResponseText(groups, completedGroup)
							})
						})
						trailing := ui.Row().Key("trailing").Style(mygostyle.MinWidth(0), mygostyle.NoShrink(true), mygostyle.Gap(8), mygostyle.Justify(mygostyle.End), mygostyle.Align(mygostyle.Center))
						trailing.Style(mygostyle.Dynamic(func() mygostyle.Attr {
							if _, desktopHint := turnHint(); desktopHint {
								return mygostyle.NoShrink(true)
							}
							return mygostyle.Grow(1)
						}))
						trailing.Children(func() {
							if app.Mobile {
								ui.Dynamic(func() {
									if phoneHint, _ := turnHint(); phoneHint != "" {
										ui.Text(tr("No response yet")).Style(mygostyle.NoShrink(true), mygostyle.SingleLine(true), mygostyle.FontSize(12), mygostyle.TextColor(widgets.WarnInk)).Tooltip(phoneHint)
									}
								})
							}
							if app.WorkingAccessory != nil {
								ui.Row().Key("accessory").Children(app.WorkingAccessory)
							} else if !app.Mobile && app.DesktopAccessory != nil {
								ui.Row().Key("accessory").Children(func() { app.DesktopAccessory(ui.Untrack(getThread)) })
							}
						})
					})
				})
			})
		}

		if floating {
			refreshFooter := func() {
				c.After(0, func() { app.sigFooterRev().Update(func(v uint64) uint64 { return v + 1 }) })
			}
			app.footer = &footer
			refreshFooter()
			ui.OnCleanup(func() {
				if app.footer == &footer {
					app.footer = nil
					refreshFooter()
				}
			})
		} else {
			footer()
		}

		ui.OnCleanup(func() {
			if state.el == listEl {
				state.el = nil
				state.scroll = nil
			}
			if app.previewThread == tid && app.previewImage != nil {
				app.setPreviewImage(nil)
			}
		})
	})

	app.imageDialog()
}

// messageRows is the list of a conversation's message groups.
func (app *View) messageRows(getThread func() model.Thread, state *ListHandle, getGroups func() []msgfmt.MessageGroup, sender string, padding mygostyle.Attr, fresh bool) *ui.ListElement[any, any] {
	// List replaces a row when its item changes, even with the same key.
	// Give it identities and let the mounted rows read their live content.
	keys := ui.NewMemoFunc(func() []any {
		groups := getGroups()
		keys := make([]any, len(groups))
		for i, g := range groups {
			keys[i] = msgfmt.MessageViewKey(g.Messages[0])
		}
		return keys
	}, slices.Equal[[]any])
	completedGroup := ui.NewMemo(func() int {
		_, completed := turnFooterStatus(getThread(), getGroups(), sender != "")
		return completed
	})
	gap := app.listPadding()
	if sender != "" {
		if app.Mobile {
			gap = 20
		} else {
			gap = 12
		}
	}
	list := ui.List(keys, func(key any) any { return key }, func(key any, r ui.ListRow) {
		var last msgfmt.MessageGroup
		rowGroup := ui.NewMemoFunc(func() msgfmt.MessageGroup {
			groups := getGroups()
			idx := r.Index()
			if idx >= 0 && idx < len(groups) && msgfmt.MessageViewKey(groups[idx].Messages[0]) == key {
				last = groups[idx]
				return last
			}
			for _, g := range groups {
				if msgfmt.MessageViewKey(g.Messages[0]) == key {
					last = g
					break
				}
			}
			return last
		}, func(a, b msgfmt.MessageGroup) bool {
			return sameRenderedGroup(a, b)
		})
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MaxWidth(app.ContentWidth())).Children(func() {
				render := func() {
					app.groupView(rowGroup.Get, func() bool { return r.Index() != completedGroup.Get() }, func() string {
						return msgfmt.ResponseText(getGroups(), r.Index())
					}, state, sender)
				}
				// A receipt can acquire a member's attribution after history
				// loads, changing the speaker without changing its item key.
				if sender != "" {
					ui.DynamicOn(func() bool { return rowGroup.Get().User }, func(bool) { render() })
				} else {
					render()
				}
			})
		})
	}).RowStyle(mygostyle.Of(mygostyle.Width(mygostyle.Fill), mygostyle.MinWidth(0))).FollowEnd().Style(mygostyle.Grow(1), mygostyle.MinHeight(0), padding, mygostyle.Gap(gap))
	if !fresh {
		list.FollowAnimation(widgets.SpringSmooth).MoveAnimation(widgets.SpringSmooth)
	}
	return list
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

// ContentWidth is how wide the messages, and what lines up with them, grow.
func (app *View) ContentWidth() float32 { return widgets.ReadableContentWidth }

func (app *View) bodyFontSize(c *ui.Context) float32 {
	if app.Md.Theme != nil && app.Md.Theme.FontSize > 0 {
		return app.Md.Theme.FontSize
	}
	return c.Theme().FontSize
}

func (app *View) desktopFontSizeKey() float32 {
	if app.Mobile {
		return 0
	}
	return widgets.DesktopMessageFontSize()
}

func (app *View) activityFontSize() float32 {
	if app.Mobile {
		return widgets.TypeMeta
	}
	return widgets.DesktopActivityFontSize(widgets.DesktopMessageFontSize())
}

func (app *View) TurnStatusVisible(t model.Thread) bool {
	hintRev, dirtyFrom := hostDirtyHint(app.C)
	label, completedGroup := turnFooterStatus(t, app.Groups.ofThread(t, app.C.ViewRevision(), hintRev, dirtyFrom), app.imName() != "")
	return label != "" || completedGroup >= 0
}

func (app *View) GroupView(g msgfmt.MessageGroup) {
	app.groupView(func() msgfmt.MessageGroup { return g }, func() bool { return true }, func() string {
		return msgfmt.ResponseText([]msgfmt.MessageGroup{g}, 0)
	}, nil, app.imName())
}

const (
	replyGap    = 14
	activityGap = 4
)

func (app *View) groupView(group func() msgfmt.MessageGroup, inlineFooter func() bool, responseText func() string, rows *ListHandle, sender string) {
	if ui.Untrack(group).User {
		ui.Dynamic(func() { app.userGroupView(group(), rows) })
		return
	}
	hovered := ui.NewSignal(false)
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(activityGap)).OnHover(func(in bool) { hovered.Set(in) }).Children(func() {
		ui.Show(func() bool { return group().ShowTimestamp }, func() {
			ui.Text(func() string { return msgfmt.FormatMessageTimestamp(group().Timestamp) }).Style(mygostyle.AlignSelf(mygostyle.Start), mygostyle.TextColor(widgets.Muted), mygostyle.FontSize(11), widgets.TabularNums, mygostyle.Margin(0, 0, replyGap-activityGap, 0))
		})
		ui.Column().Key("runs").Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
			if sender == "" {
				app.replyRuns(group, rows, true)
			} else {
				app.imReply(sender, group, rows)
			}
		})
		ui.Show(func() bool { return !group().Streaming }, func() {
			ui.Dynamic(func() { app.turnFilesView(group(), rows, sender != "") })
			ui.Show(inlineFooter, func() {
				ui.Dynamic(func() { app.groupFooter(group(), hovered, responseText, sender != "") })
			})
		})
	})
}

func (app *View) replyRuns(group func() msgfmt.MessageGroup, rows *ListHandle, showGenerated bool) {
	type replyItem struct {
		key       any
		plan      []model.PresentedPlanStep
		run       msgfmt.ActivityRun
		groupID   int
		gap       float32
		streaming bool
	}
	ui.ForStore(func() []replyItem {
		g := group()
		plan, bodyMsgs := msgfmt.ExtractTurnPlan(g.Messages)
		runs := msgfmt.ActivityRuns(bodyMsgs)

		var items []replyItem
		prevActivity := false
		nextGap := func(isActivity bool) float32 {
			if len(items) == 0 {
				return 0
			}
			if prevActivity || isActivity {
				return activityGap
			}
			return replyGap
		}
		appendPlan := func() {
			items = append(items, replyItem{
				key:       fmt.Sprintf("plan:%d", g.ID),
				plan:      plan.Steps,
				groupID:   g.ID,
				gap:       nextGap(true),
				streaming: g.Streaming,
			})
			prevActivity = true
		}

		planInsert := -1
		if len(plan.Steps) > 0 {
			planInsert = len(runs)
			if n := len(runs); n > 0 {
				last := runs[n-1]
				if g.Streaming && last.Activity {
					// Pin live checklist directly above the active trailing tool group.
					planInsert = n - 1
				} else if !g.Streaming && !last.Activity && len(last.Messages) > 0 && last.Messages[0].Role == "assistant" {
					// Keep completed plan compact right above the final reply.
					planInsert = n - 1
				}
			}
		}

		for i, run := range runs {
			if i == planInsert {
				appendPlan()
			}
			isAct := run.Activity || (len(run.Messages) > 0 && run.Messages[0].Role != "assistant" && run.Messages[0].Role != "answer")
			items = append(items, replyItem{
				key:       msgfmt.MessageViewKey(run.Messages[0]),
				run:       run,
				groupID:   g.ID,
				gap:       nextGap(isAct),
				streaming: g.Streaming && i == len(runs)-1,
			})
			prevActivity = isAct
		}
		if planInsert == len(runs) {
			appendPlan()
		}
		return items
	}, func(item replyItem) any {
		return item.key
	}, func(item *ui.Store[replyItem]) {
		margin := mygostyle.Dynamic(func() mygostyle.Attr { return mygostyle.Margin(item.Get().gap, 0, 0, 0) })
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), margin).Children(func() {
			// A plan has its own key for the whole reply. Keep the disclosure
			// mounted as new plan messages arrive or the row moves.
			if cur := item.Peek(); cur.plan != nil {
				app.planChecklistView(cur.groupID, func() []model.PresentedPlanStep {
					return item.Get().plan
				}, func() bool { return item.Get().streaming }, rows)
				return
			}
			ui.Show(func() bool {
				cur := item.Get()
				return len(cur.run.Messages) > 0 && cur.run.Messages[0].Role == "assistant"
			}, func() {
				app.assistantText(item.Peek().key, func() string {
					cur := item.Get()
					if len(cur.run.Messages) == 0 {
						return ""
					}
					return msgfmt.Message(cur.run.Messages[0]).Content
				}, func() bool {
					cur := item.Get()
					if len(cur.run.Messages) == 0 {
						return true
					}
					return !cur.streaming || cur.run.Messages[0].Status == "completed"
				}, rows)
			}, func() {
				ui.Dynamic(func() {
					cur := item.Get()
					switch {
					case len(cur.run.Messages) > 0 && cur.run.Messages[0].Role == "user":
						m := cur.run.Messages[0]
						app.delegationReceipt(msgfmt.MessageGroup{ID: m.ID}, m.Delegations, rows)
					case len(cur.run.Messages) > 0 && cur.run.Messages[0].Role == "answer":
						app.questionAnswerCard(cur.run.Messages[0])
					case len(cur.run.Messages) > 0:
						app.activityRunView(cur.run, cur.streaming, rows)
					}
				})
			})
			if showGenerated {
				app.generatedImagesView(func() msgfmt.ActivityRun { return item.Get().run })
				app.generatedRows(func() msgfmt.ActivityRun { return item.Get().run }, rows)
			}
		})
	})
}

func (app *View) userGroupView(g msgfmt.MessageGroup, rows *ListHandle) {
	if tasks := msgfmt.DelegationResults(g.Messages[0]); len(tasks) > 0 {
		app.delegationReceipt(g, tasks, rows)
		return
	}
	if src := msgfmt.MessageSourceOf(g.Messages[0]); src != nil {
		app.sourceMessage(g, src, rows)
		return
	}
	if app.UserGroup != nil {
		app.UserGroup(g)
		return
	}
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(4)).Children(func() {
		if g.ShowTimestamp {
			ui.Text(msgfmt.FormatMessageTimestamp(g.Timestamp)).Style(mygostyle.AlignSelf(mygostyle.End), mygostyle.TextColor(widgets.Muted), mygostyle.FontSize(11), widgets.TabularNums)
		}
		app.messageView(g.Messages[0], false, rows)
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
func (app *View) groupFooter(g msgfmt.MessageGroup, hovered *ui.Signal[bool], responseText func() string, im bool) {
	if im && !slices.ContainsFunc(g.Messages, func(m model.Message) bool { return m.Role == "assistant" }) {
		return
	}
	footer := ui.Row().Style(mygostyle.Align(mygostyle.Center), mygostyle.Gap(8), mygostyle.Height(app.activityRowHeight()))
	if im && !app.Mobile {
		footer.Style(mygostyle.Padding(0, 0, 0, 41))
	} else if im && app.Mobile {
		footer.Style(mygostyle.Margin(-4, 0, 0, 0))
	}
	footer.Children(func() {
		elapsed := ""
		if !im {
			elapsed = msgfmt.TurnElapsedLabel(g.Messages, false)
		}
		if elapsed != "" {
			widgets.MutedText(elapsed).Style(mygostyle.FontFeatures("tnum")).Tooltip(msgfmt.FormatMessageTimestamp(g.Timestamp))
		}
		// A reply that lists its files counts their lines there.
		if stats := g.DiffStats; len(g.Files) == 0 && (stats.Added > 0 || stats.Deleted > 0) {
			ui.Row().Key("diff-stats").Style(mygostyle.Gap(4), mygostyle.Align(mygostyle.Center)).Children(func() {
				if elapsed != "" {
					ui.Text("·").Style(mygostyle.TextColor(widgets.Muted), mygostyle.FontSize(11))
				}
				diffStatsView(stats, true)
			})
		}
		ui.Show(func() bool {
			return app.Mobile || hovered.Get() || app.isCopied(g.ID)
		}, func() {
			app.responseActions(g, responseText)
		})
	})
}

const copiedFeedbackTTL = 1600 * time.Millisecond

func (app *View) isCopied(id int) bool {
	_ = app.sigCopiedRev().Get()
	if !app.Copied[id] {
		return false
	}
	if ts, ok := app.copiedAt[id]; ok && time.Since(ts) >= copiedFeedbackTTL {
		return false
	}
	return true
}

func (app *View) responseActions(g msgfmt.MessageGroup, responseText func() string) {
	c := ui.Current()
	size, gap := float32(28), float32(8)
	copyAlign, handoffAlign := mygostyle.Center, mygostyle.Center
	copyPad, handoffPad := mygostyle.Padding(0, 6), mygostyle.Padding(0, 6)
	if app.Mobile {
		size, gap, copyAlign, handoffAlign = 44, 0, mygostyle.Start, mygostyle.Start
		copyPad, handoffPad = mygostyle.Padding(0, 6, 0, 2), mygostyle.Padding(0, 6, 0, 0)
	}
	// Shown on hover, the actions fade in and out.
	ui.Row().Style(mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Gap(gap), widgets.CrossFade).Children(func() {
		b := widgets.Quiet().Key("copy").Style(widgets.HoverColors, mygostyle.Width(size), mygostyle.Height(size), copyPad, mygostyle.Justify(copyAlign)).Label(tr("Copy response")).Tooltip(tr("Copy response"))
		b.Children(func() {
			ui.DynamicOn(func() bool { return app.isCopied(g.ID) }, func(copied bool) {
				name, tint := "copy", widgets.Muted
				if copied {
					name, tint = "check", widgets.Success
				}
				widgets.Icon(name, 15, tint).ContentTransition(ui.ContentTransition{Animation: widgets.SpringQuick})
			})
		})
		b.OnClick(func() {
			text := responseText()
			if text == "" {
				return
			}
			c.WriteClipboard(text)
			if app.Copied == nil {
				app.Copied = map[int]bool{}
			}
			if app.copiedAt == nil {
				app.copiedAt = map[int]time.Time{}
			}
			id := g.ID
			now := time.Now()
			app.Copied[id] = true
			app.copiedAt[id] = now
			app.bumpCopied()
			c.After(copiedFeedbackTTL, func() {
				if app.copiedAt[id] == now {
					delete(app.Copied, id)
					delete(app.copiedAt, id)
					app.bumpCopied()
				}
			})
		})
		h := widgets.Quiet().Key("handoff").Style(widgets.HoverColors, mygostyle.Width(size), mygostyle.Height(size), handoffPad, mygostyle.Justify(handoffAlign)).Label(tr("Hand off to a new conversation")).Tooltip(tr("Hand off to a new conversation"))
		h.Children(func() { widgets.Icon("arrow-up-right", 15, widgets.Muted) })
		h.OnClick(func() {
			if app.OnHandoff != nil {
				app.OnHandoff()
			}
		})
	})
}

func (app *View) Chevron(open any) {
	widgets.Turn(widgets.Icon("chevron-down", 14, widgets.Muted), open, 180)
}

// holdPlace keeps the message list where it is as a fold in its row opens
// or closes, so that the line clicked stays under the pointer rather than
// the list following its end as the row grows.
func holdList(rows *ListHandle) {
	if rows != nil {
		rows.HoldPlace()
	}
}

func (app *View) MessageView(m model.Message, streaming bool) {
	app.messageView(m, streaming, nil)
}

func (app *View) messageView(m model.Message, streaming bool, rows *ListHandle) {
	if msgfmt.IsDelegationCall(m) {
		// The service supplies the live card; parse the call only without it.
		card := model.DelegationCard{}
		if len(m.Delegations) > 0 {
			card = m.Delegations[0]
		} else {
			_, card, _ = msgfmt.DelegationCall(m)
		}
		app.delegationCall(m.ID, card, rows)
		return
	}
	presented := msgfmt.Message(m)
	m.Presentation = &presented
	m.Content = presented.Content
	switch m.Role {
	case "answer":
		app.questionAnswerCard(m)
		return
	case "memory":
		if app.MemoryNotice != nil {
			app.MemoryNotice(m.Memory)
		} else if m.Memory != nil && m.Memory.Explicit {
			ui.Text(tr("Miya memory changed. View it on the memory page; edit on your desktop.")).Style(mygostyle.FontSize(12), mygostyle.TextColor(widgets.Muted))
		}
		return
	case "error":
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Padding(16), mygostyle.Gap(10), mygostyle.BorderWidth(1), mygostyle.BorderColor(widgets.Line), mygostyle.Radius(16)).Children(func() {
			widgets.Icon("alert-circle", 16, widgets.WarnInk)
			ui.Text(msgfmt.NativeText(tr(m.Content))).Style(mygostyle.Grow(1), mygostyle.MinWidth(0)).Selectable()
			if t := app.C.ViewThread(); msgfmt.RetryableError(t, m) {
				size := float32(28)
				if app.Mobile {
					size = 44
				}
				b := widgets.Quiet().Key("retry-response").Style(widgets.HoverColors, mygostyle.Width(size), mygostyle.Height(size), mygostyle.NoShrink(true), mygostyle.Padding(0, 6), mygostyle.Justify(mygostyle.Center)).
					Disabled(t.Busy || t.Loading).Label(tr("Retry response")).Tooltip(tr("Retry response"))
				b.Children(func() { widgets.Icon("refresh", 16, widgets.Muted) })
				b.OnClick(func() {
					if app.OnRetry != nil {
						app.OnRetry(appmodel.RetryRequest{ThreadID: t.ID, MessageID: m.ID})
					}
				})
			}
		})
		return
	case "user":
		m.Content = msgfmt.WithoutBotIntro(m.Content)
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			if len(m.Images) > 0 {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Wrap(true), mygostyle.Justify(mygostyle.End), mygostyle.Gap(8)).Children(func() {
					for i, src := range m.Images {
						ui.Box().Key(i).Children(func() {
							app.imageThumbnail(src)
						})
					}
				})
			}
			// Short prompts stay compact; long ones wrap within a bounded bubble.
			maxW := mygostyle.Px(540)
			if app.Mobile {
				maxW = mygostyle.Percent(100)
			}
			bubble := ui.Column().Style(mygostyle.AlignSelf(mygostyle.End), mygostyle.MaxWidth(maxW), mygostyle.MinWidth(0), mygostyle.Background(widgets.Bubble), mygostyle.Radius(16), mygostyle.Padding(12, 16), mygostyle.Gap(8))
			if ui.Untrack(app.imName) != "" {
				if app.Mobile {
					bubble.Style(mygostyle.MaxWidth(mygostyle.Percent(82)), mygostyle.Radius(18, 18, 6, 18), mygostyle.Padding(10, 15), mygostyle.Background(widgets.Bubble.Mix(widgets.Accent, 0.14)))
				} else {
					bubble.Style(mygostyle.MaxWidth(mygostyle.Percent(82)), mygostyle.Radius(16, 4, 16, 16), mygostyle.Padding(10, 14), mygostyle.Background(widgets.Bubble.Mix(widgets.Accent, 0.12)))
				}
			}
			bubble.Children(func() {
				app.threadMessage(m)
			})
		})
		return
	case "assistant":
		app.assistantText(msgfmt.MessageViewKey(m), func() string { return m.Content }, func() bool { return !streaming || m.Status == "completed" }, rows)
		return
	}
	hasDetails := strings.TrimSpace(m.Content) != "" || len(presented.Plan) > 0 || len(presented.Changes) > 0 || len(m.Agents) > 0 || len(m.Images) > 0
	isExpanded := func() bool { return hasDetails && app.isOpen(m.ID) }
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(6)).Children(func() {
		title := msgfmt.NativeText(presented.Title)
		if s := subagent.Summary(m.Agents); s != "" {
			title += " · " + msgfmt.NativeText(s)
		}
		var header ui.Element
		if hasDetails {
			header = widgets.Quiet().Key("header").Style(widgets.HoverColors)
		} else {
			header = ui.Row().Key("header").Style(mygostyle.Align(mygostyle.Center), mygostyle.Gap(8))
		}
		header.Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(28), mygostyle.Padding(0, 0)).Label(title)
		active := m.Status == "inProgress" || m.Status == "in_progress" || subagent.AnyActive(m.Agents)
		header.Children(func() {
			activityStepIcon(presented.Icon, m.Status, msgfmt.ActivityApp(m, presented), active)
			titleColor := widgets.Muted
			if active {
				titleColor = widgets.Ink
			}
			ui.Text(title).Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"), mygostyle.FontSize(app.activityFontSize()), mygostyle.TextColor(titleColor))
			if active && m.StartedAtMs > 0 {
				ui.Dynamic(func() {
					_ = app.sigLiveTick().Get()
					if elapsed := time.Now().UnixMilli() - m.StartedAtMs; elapsed >= 1000 {
						ui.Text(msgfmt.FormatElapsed(elapsed)).Style(mygostyle.NoShrink(true), mygostyle.SingleLine(true), mygostyle.FontSize(11), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(widgets.Muted))
					}
				})
			}
			if hasDetails {
				app.Chevron(isExpanded)
			}
		})
		if hasDetails {
			header.OnClick(func() {
				holdList(rows)
				app.toggleOpen(m.ID)
			})
		}
		if streaming && active && strings.EqualFold(m.Kind, "reasoning") {
			if preview := msgfmt.ReasoningPreview(presented.Content); preview != "" {
				ui.Show(func() bool { return !isExpanded() }, func() {
					ui.Text(msgfmt.NativeText(preview)).Style(
						mygostyle.Width(mygostyle.Fill), mygostyle.MinWidth(0),
						mygostyle.SingleLine(true), mygostyle.Ellipsis("…"),
						mygostyle.Padding(0, 0, 0, 22), mygostyle.FontSize(11), mygostyle.TextColor(widgets.Muted),
					)
				})
			}
		}
		ui.Show(isExpanded, func() {
			ui.Column().Key("detail").Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.Margin(0, 0, 0, 6), mygostyle.Padding(2, 0, 2, 14), mygostyle.BorderColor(widgets.Line), mygostyle.BorderWidth(0, 0, 0, 1), widgets.FoldReveal).Children(func() {
				app.activityDetail(m, presented)
			})
		})
	})
}

func stripImagePlaceholders(s string) string {
	if strings.IndexByte(s, '[') < 0 {
		return s
	}
	return model.ImagePlaceholder.ReplaceAllString(s, "")
}

func (app *View) markdown(m model.Message, streaming bool) {
	content := stripImagePlaceholders(m.Content)
	ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinWidth(0)).Children(func() {
		if streaming {
			markdown.Stream(content, false, &app.Md)
		} else {
			markdown.View(content, app.findMarkdown(msgfmt.MessageViewKey(m), &app.Md))
		}
	})
}

func (app *View) activityDetail(m model.Message, presentation model.MessagePresentation) {
	if len(presentation.Plan) > 0 {
		ui.Column().Style(mygostyle.Gap(8), mygostyle.Padding(12), mygostyle.Background(widgets.Subtle), mygostyle.Radius(8)).Children(func() {
			for i, p := range presentation.Plan {
				marker, color := "○", widgets.Muted
				switch strings.ToLower(p.Status) {
				case "completed", "done":
					marker, color = "✓", widgets.Success
				case "in_progress", "inprogress":
					marker, color = "◉", widgets.Ink
				case "failed":
					marker = "✕"
				case "skipped":
					marker, color = "–", widgets.Muted
				}
				ui.Row().Key(i).Style(mygostyle.Gap(8), mygostyle.Align(mygostyle.Start)).Children(func() {
					ui.Text(marker).Style(mygostyle.TextColor(color))
					ui.Text(p.Step).Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.TextColor(color), mygostyle.FontSize(12))
				})
			}
		})
		return
	}
	if len(m.Agents) > 0 {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.Gap(8)).Children(func() {
			subAgentList(m.Agents)
			// An adapter leaves the content empty when the list says it all.
			if strings.TrimSpace(m.Content) != "" {
				app.activityBody(presentation)
			}
		})
		return
	}
	if len(m.Images) > 0 {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.Gap(8)).Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Wrap(true), mygostyle.Gap(8)).Children(func() {
				for i, src := range m.Images {
					ui.Box().Key(i).Children(func() {
						app.imageThumbnail(src)
					})
				}
			})
			if strings.TrimSpace(presentation.Content) != "" {
				app.activityBody(presentation)
			}
		})
		return
	}
	app.activityBody(presentation)
}

func (app *View) activityBody(presentation model.MessagePresentation) {
	switch presentation.Format {
	case "markdown":
		markdown.View(msgfmt.FormatCitations(presentation.Content, false), app.assistantMarkdown())
	case "files":
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() {
			for i, f := range presentation.Changes {
				ui.Column().Key(i).Style(mygostyle.Gap(6)).Children(func() {
					ui.Text(f.Path).Style(mygostyle.FontSize(12)).Selectable()
					diffView(f.Diff)
				})
			}
		})
	case "diff":
		diffView(presentation.Content)
	default:
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.Background(widgets.CodeBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(widgets.CodeBorder), mygostyle.Radius(8), mygostyle.Padding(11, 13)).Children(func() {
			ui.Text(msgfmt.NativeText(presentation.Content)).Style(mygostyle.Font(widgets.MonoFont), mygostyle.FontSize(12), mygostyle.LineHeight(1.5), mygostyle.TextColor(widgets.CodeInk)).Selectable()
		})
	}
}

func (app *View) listPadding() float32 {
	if app.Mobile {
		return 16
	}
	return 28
}

func (app *View) ThreadInput(state *InlineThreadInput, raw, owner, label, placeholder string, size, width float32, minLines, maxLines int, changed func(string)) ui.Element {
	c := ui.Current()
	notify := func(text string) {
		if changed != nil {
			changed(text)
		}
	}
	state.Style, state.Title = MentionStyle(size), app.ReferenceTitle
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
			if ref, ok := model.ParseThreadURL(a.URL); ok {
				fresh := state.Style.attachment(ref, a.Name)
				a.Draw, a.Width, a.Height = fresh.Draw, fresh.Width, fresh.Height
				continue
			}
			if _, ok := model.ParseAgentURL(a.URL); ok {
				fresh := state.Style.tagAttachment(a.URL, a.Name, "# ")
				a.Draw, a.Width, a.Height = fresh.Draw, fresh.Width, fresh.Height
			}
		}
	}
	paste := func() {
		// File managers and image sources may also offer plain text. Read
		// attachment formats first, before falling back to that text.
		clipboard := c.Clipboard().Data(transfer.FileList, transfer.URIList, transfer.PNG, transfer.Text)
		if !app.Mobile && app.PasteAttachments != nil && app.PasteAttachments(clipboard) {
			return
		}
		if text, err := clipboard.Read(transfer.Text); err == nil && len(text) > 0 {
			state.insert(string(text))
			state.Sync(state.Raw, notify)
		}
	}
	copySelection := func(cut bool) {
		a, z := state.Doc.Selection()
		if a == z {
			return
		}
		start, end := min(a, z), max(a, z)
		c.WriteClipboard(InlineThreadRaw(state.Doc.Text().Slice(start, end)))
		if cut {
			state.Doc.Edit(func(e *richtext.Edit) { e.ReplaceString(start, end, "", richtext.Attributes{}); e.Select(start, start) })
			state.Sync(state.Raw, notify)
		}
	}
	var in ui.Element
	contextMenu := func(menu *ui.Menu) {
		a, z := state.Doc.Selection()
		selection := state.Doc.Text().Slice(min(a, z), max(a, z))
		mentions := model.ThreadMentions(InlineThreadRaw(selection))
		menu.Item(tr("Copy session link")).Disabled(len(mentions) != 1).OnClick(func() {
			if len(mentions) == 1 {
				c.WriteClipboard(mentions[0].Ref.URL())
				in.Focus()
			}
		})
		menu.Item(tr("Copy")).Disabled(a == z).OnClick(func() {
			copySelection(false)
			in.Focus()
		})
		menu.Item(tr("Cut")).Disabled(a == z).OnClick(func() {
			copySelection(true)
			in.Focus()
		})
		menu.Item(tr("Paste")).OnClick(func() {
			paste()
			in.Focus()
		})
		menu.Item(tr("Paste as conversation reference")).OnClick(func() {
			in.Focus()
			if data, err := c.Clipboard().Data(transfer.Text).Read(transfer.Text); err == nil {
				if ref, ok := model.ParseThreadURL(strings.TrimSpace(string(data))); ok {
					state.insert(model.ReferenceText(ref, app.ReferenceTitle(ref)))
					state.Sync(state.Raw, notify)
				} else if app.SetNotice != nil {
					app.SetNotice(tr("No valid session link in the clipboard"))
				}
			}
		})
		menu.Item(tr("Select all")).OnClick(func() {
			state.Doc.SetSelection(0, state.Doc.Text().Len())
			in.Focus()
		})
	}
	in = richtext.EditorBase(state.Doc, richtext.EditorOptions{
		Label:       label,
		Placeholder: placeholder,
		NoMarkdown:  true,
		Font:        state.Style.Font.Family,
		FontSize:    state.Style.Font.Size,
		LineHeight:  state.Style.Font.LineHeight,
		Menu:        contextMenu,
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			if mods == ui.Cmd {
				switch key {
				case ui.KeyC, ui.KeyX:
					copySelection(key == ui.KeyX)
					return true
				case ui.KeyV:
					paste()
					return true
				}
			}
			if key == ui.KeyV && mods == ui.Cmd|ui.Shift|ui.Alt {
				paste()
				return true
			}
			return state.OnKey != nil && state.OnKey(key, mods)
		},
		OnChange: func() {
			state.Sync(state.Raw, notify)
			state.anchor, state.caret = state.Doc.Selection()
		},
		OnCommand: func(name string) bool {
			switch name {
			case "paste", "pasteAndMatchStyle":
				paste()
				return true
			case "copy":
				copySelection(false)
				return true
			case "cut":
				copySelection(true)
				return true
			}
			return false
		},
	})
	revSig := state.sigRev()
	heightFn := func() mygostyle.Length {
		_ = revSig.Get()
		w := width
		if sz := in.Size().Get(); sz.Width > 0 {
			w = sz.Width
		}
		spans := InlineThreadSpans(state.Doc.Text(), size)
		h := ui.ShapeRichText(spans, state.Style.Font.Style(), max(1, w)).Height
		lineHeight := size * 1.6
		h = max(float32(minLines)*lineHeight, min(float32(maxLines)*lineHeight, h))
		return mygostyle.Px(h)
	}
	in.Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.Height(heightFn)).FocusRing(false).KeyboardDismiss()
	if state.OnLongPress != nil {
		in.OnLongPress(state.OnLongPress)
	}
	if state.OnPointer != nil {
		in.OnPointer(state.OnPointer)
	}
	state.EditMenu = contextMenu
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

func (app *View) threadMessage(message model.Message) {
	if message.Role == "user" {
		message.Content = msgfmt.WithoutBotIntro(msgfmt.Message(message).Content)
	}
	content, tags := app.ThreadReferenceContent(message.Content)
	if len(tags) == 0 {
		message.Content = content
		app.markdown(message, false)
		return
	}
	options := &markdown.Options{
		OnLink:    app.Md.OnLink,
		LoadImage: app.Md.LoadImage,
		Theme:     app.Md.Theme,
		LinkMenu:  app.Md.LinkMenu,
		CodeLink:  app.Md.CodeLink,
		Menu:      app.Md.Menu,
	}
	options.Block = func(doc *parser.Document, index int) bool {
		if app.Md.Block != nil && app.Md.Block(doc, index) {
			return true
		}
		c := ui.Current()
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
		bodySize := app.bodyFontSize(c)
		style := MentionStyle(bodySize)
		type piece struct {
			span        ui.Span
			link, label string
		}
		var pieces []piece
		text := richtext.ParseMarkdown(b.String())
		for _, run := range text.Runs(0, text.Len()) {
			a := run.Attributes
			dest := a.Link
			attrs := []mygostyle.Attr{
				mygostyle.FontWeight(mygostyle.Weight(a.Weight)),
				mygostyle.Italic(a.Italic),
				mygostyle.Underline(a.Underline),
				mygostyle.Strikethrough(a.Strikethrough),
			}
			if a.Code {
				attrs = append(attrs, mygostyle.Font(widgets.MonoFont), mygostyle.FontSize(bodySize*0.84), mygostyle.Background(mygostyle.Palette.Text.Alpha(.06)), mygostyle.PaddingX(3), mygostyle.Radius(4))
				if dest == "" && options.CodeLink != nil {
					if link, ok := options.CodeLink(run.Text); ok {
						dest = link
						attrs = append(attrs, mygostyle.Underline(true))
					}
				}
			}
			base := ui.Span{Text: run.Text, Style: mygostyle.Of(attrs...)}
			end := 0
			for _, match := range mentionPlaceholder.FindAllStringSubmatchIndex(run.Text, -1) {
				i, _ := strconv.Atoi(run.Text[match[2]:match[3]])
				if i >= len(mentions) {
					continue
				}
				before := base
				before.Text = run.Text[end:match[0]]
				mention := mentions[i]
				title := strings.TrimSpace(mention.Title)
				if title == "" {
					title = app.ReferenceTitle(mention.Ref)
				}
				pieces = append(pieces, piece{span: before, link: dest, label: before.Text}, piece{
					span: ui.Span{Text: "@ " + textutil.ClipRunes(strings.Join(strings.Fields(title), " "), 22), Style: mygostyle.Of(mygostyle.FontWeight(500), mygostyle.TextColor(style.ink), mygostyle.Background(style.background), mygostyle.PaddingX(4), mygostyle.Radius(5))},
					link: mention.Ref.URL(), label: title,
				})
				end = match[1]
			}
			base.Text = run.Text[end:]
			pieces = append(pieces, piece{span: base, link: dest, label: base.Text})
		}
		ui.Column().Selectable().Children(func() {
			ui.RichText(func() {
				for i, part := range pieces {
					if part.span.Text == "" {
						continue
					}
					if part.link == "" {
						ui.Spans([]ui.Span{part.span}).Key(i)
						continue
					}
					link := ui.Link(part.span.Text, part.link).Key(i).Style(part.span.Style).Label(part.label)
					if app.Md.LinkMenu != nil {
						link.ContextMenu(func(m *ui.Menu) { app.Md.LinkMenu(m, part.link) })
					}
					link.OnClick(func() {
						if app.Md.OnLink != nil {
							app.Md.OnLink(part.link)
						}
					})
				}
			}).Style(mygostyle.MinWidth(0), mygostyle.FontSize(func() float32 { return app.bodyFontSize(c) }), mygostyle.LineHeight(1.6), mygostyle.Pretty(true))
		})
		return true
	}
	ui.Column().Style(mygostyle.MinWidth(0)).Children(func() {
		markdown.View(strings.TrimRight(content, "\n"), app.findMarkdown(msgfmt.MessageViewKey(message), options))
	})
}
