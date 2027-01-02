package desktopui

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

const (
	paneHeaderHeight float32 = 36
	paneGutterSize   float32 = 6
	paneTrayPadding  float32 = 6
	paneCardRadius   float32 = 12
)

type paneDrag struct {
	ID int
}

type paneMatchKey int

func (app *App) ensurePanes() *PaneLayout {
	if app.panes == nil {
		curID := 0
		cwd := app.Workspace
		if app.C != nil {
			curID = app.C.Current().ID
			if app.C.State() != nil && app.C.State().Cwd != "" {
				cwd = app.C.State().Cwd
			}
		}
		app.panes = NewPaneLayout(curID, cwd)
	}
	if app.paneTreeRev == nil {
		app.paneTreeRev = ui.NewSignal[uint64](0)
	}
	if app.draggingPaneID == nil {
		app.draggingPaneID = ui.NewSignal(0)
	}
	if app.paneResizing == nil {
		app.paneResizing = ui.NewSignal(false)
	}
	return app.panes
}

func (app *App) bumpPaneTree() {
	if app.paneTreeRev != nil {
		app.paneTreeRev.Update(func(v uint64) uint64 { return v + 1 })
	}
	app.syncVisiblePaneThreads()
}

func (app *App) syncVisiblePaneThreads() {
	if app.C == nil {
		return
	}
	if app.panes == nil || !app.panes.IsMulti() {
		app.C.SetVisibleThreads(nil)
		return
	}
	var ids []int
	for _, leaf := range app.panes.Leaves() {
		if leaf.ID == app.panes.ActiveID || leaf.ThreadID <= 0 {
			continue
		}
		ids = append(ids, leaf.ThreadID)
	}
	app.C.SetVisibleThreads(ids)
}

func (app *App) inTiledMode() bool {
	return app.Section == "" && app.panes != nil && app.panes.IsMulti()
}

// SplitActivePane splits the currently focused pane along axis, opening either
// the given threadID (0 starts a fresh session in the new pane).
func (app *App) SplitActivePane(axis SplitAxis, threadID int) {
	layout := app.ensurePanes()
	// The home page can change projects without changing the draft's ID.
	if !layout.IsMulti() {
		layout.SyncActiveThread(app.C.Current().ID, app.C.State().Cwd)
	}
	app.SplitPane(layout.Active().ID, axis, threadID)
}

// SplitPane splits a specific pane, opening threadID or a fresh session.
func (app *App) SplitPane(paneID int, axis SplitAxis, threadID int) {
	layout := app.ensurePanes()
	ws := app.C.State().Cwd
	if node := layout.Find(paneID); node != nil && node.Workspace != "" {
		ws = node.Workspace
	}
	if threadID > 0 {
		if tw := app.C.ThreadWorkspace(threadID); tw != "" {
			ws = tw
		}
	}
	created := layout.Split(paneID, axis, threadID, ws)
	if created == nil {
		return
	}
	app.Section = ""
	app.activatePaneLocked(created)
	app.bumpPaneTree()
	app.Bump()
}

// OpenThreadInSplitPane opens t in a new horizontal split pane (or focuses it
// if it is already displayed in an existing pane).
func (app *App) OpenThreadInSplitPane(t model.Thread) {
	layout := app.ensurePanes()
	if existing := layout.FindByThread(t.ID); existing != nil {
		app.ActivatePane(existing.ID)
		return
	}
	app.SplitActivePane(SplitHorizontal, t.ID)
}

// ClosePane removes paneID from the split tree and focuses its surviving sibling.
func (app *App) ClosePane(paneID int) {
	layout := app.ensurePanes()
	if node := layout.Find(paneID); node != nil && node.IsLeaf() && node.Delegated && layout.DelegationOwner > 0 {
		app.dismissDelegatedPane(layout.DelegationOwner, node.ThreadID)
	}
	if !layout.Close(paneID) {
		return
	}
	if active := layout.Active(); active != nil {
		app.activatePaneLocked(active)
	}
	app.bumpPaneTree()
	app.Bump()
}

// CloseActivePane closes the currently focused pane when in multi-pane mode.
func (app *App) CloseActivePane() {
	layout := app.ensurePanes()
	if !layout.IsMulti() {
		return
	}
	app.ClosePane(layout.ActiveID)
}

// ActivatePane focuses paneID and synchronizes the controller's active thread
// and workspace with it.
func (app *App) ActivatePane(paneID int) {
	layout := app.ensurePanes()
	node := layout.Find(paneID)
	if node == nil || !node.IsLeaf() {
		return
	}
	already := layout.ActiveID == paneID && app.Section == ""
	layout.ActiveID = paneID
	app.Section = ""
	if !already {
		app.activatePaneLocked(node)
	}
	app.focusComposer = true
	app.syncVisiblePaneThreads()
	app.Bump()
}

func (app *App) activatePaneLocked(node *PaneNode) {
	if node == nil {
		return
	}
	targetThreadID := node.ThreadID
	if targetThreadID > 0 {
		if t := app.C.ThreadWithID(targetThreadID); t.ID != 0 {
			if ws := app.C.ThreadWorkspace(t.ID); ws != "" && ws != app.C.State().Cwd {
				_ = app.switchWorkspace(ws)
			}
			if app.C.DesktopThreadUnread(t) && !t.Busy {
				app.RevealLatestReply(t.ID)
			}
			app.C.SelectThread(t)
			app.RequestDesktopRead(t)
			app.closeMenus()
			return
		}
		// Thread no longer exists; reset pane to a fresh session.
		node.ThreadID = 0
	}
	if node.Workspace != "" && node.Workspace != app.C.State().Cwd {
		_ = app.switchWorkspace(node.Workspace)
	}
	if app.C.Current().ID != 0 {
		app.C.NewThread()
	}
	app.closeMenus()
}

// CyclePane moves focus forward or backward through open panes.
func (app *App) CyclePane(step int) {
	layout := app.ensurePanes()
	if !layout.IsMulti() {
		return
	}
	if next := layout.CycleActive(step); next != nil {
		app.activatePaneLocked(next)
		app.focusComposer = true
		app.Bump()
	}
}

// ApplyPaneGrid arranges the workspace into a rows x cols tiled grid populated
// with recent conversations plus fresh session cards.
func (app *App) ApplyPaneGrid(rows, cols int) {
	layout := app.ensurePanes()
	cur := app.C.Current()
	state := app.C.State()
	// A new conversation has no thread yet to store its draft and attachments.
	keepDraft := cur.ID == 0 && (state.Draft() != "" || len(state.Attachments()) > 0)
	layout.ApplyGrid(rows, cols, cur.ID, keepDraft, app.C.AllThreads(), state.Cwd)
	app.Section = ""
	if active := layout.Active(); active != nil {
		app.activatePaneLocked(active)
	}
	app.bumpPaneTree()
	app.Bump()
}

// ResetSinglePane collapses the tiling workspace back to the focused session.
func (app *App) ResetSinglePane() {
	layout := app.ensurePanes()
	if owner := layout.DelegationOwner; owner > 0 {
		for _, leaf := range layout.Leaves() {
			if leaf.Delegated && leaf.ThreadID > 0 {
				app.dismissDelegatedPane(owner, leaf.ThreadID)
			}
		}
	}
	layout.ResetSingle(app.C.Current().ID, app.C.State().Cwd)
	app.bumpPaneTree()
	app.Bump()
}

func (app *App) swapPanes(idA, idB int) {
	layout := app.ensurePanes()
	if layout.Swap(idA, idB) {
		app.bumpPaneTree()
		app.Bump()
	}
}

func (app *App) endPaneDrag() {
	if app.draggingPaneID != nil && app.draggingPaneID.Peek() != 0 {
		app.draggingPaneID.Set(0)
	}
}

// Clear the traffic lights and toggle before the sidebar passes them.
func (p workspacePane) tiledBarOffset(bar ui.TitleBar) float32 {
	return -titleBarHeight(bar) * max(0, 2*p.fraction()-1)
}

func topRightPaneID(layout *PaneLayout) int {
	if layout == nil {
		return 0
	}
	if layout.ZoomedID != 0 {
		return layout.ZoomedID
	}
	n := layout.Root
	for n != nil && !n.IsLeaf() {
		if n.Axis == SplitHorizontal {
			n = n.Second
		} else {
			n = n.First
		}
	}
	if n == nil {
		return 0
	}
	return n.ID
}

// tiledWorkspaceView renders the floating island split-pane canvas.
func (app *App) tiledWorkspaceView(side, tools workspacePane) {
	layout := app.ensurePanes()
	// While a divider moves, a second size transition would leave the
	// cards trailing their clipped slots.
	resizing := func() bool {
		return app.paneResizing.Get() || side.resizing() || tools.resizing()
	}
	// If the sidebar is hidden in tiled mode, keep a minimal drag strip at the
	// top so window controls and toggles stay reachable. With the sidebar open,
	// tiled cards rise to the top edge on all platforms; on Windows/Linux the
	// top-right card reserves room inside its own header for the OS controls.
	bar := ui.Current().TitleBar()
	ui.Show(func() bool { return side.fraction() < 1 }, func() {
		ui.Row().Key("tiled-topbar").Style(
			s.Height(func() float32 { return titleBarHeight(bar.Get()) }),
			s.MarginTop(func() float32 { return side.tiledBarOffset(bar.Get()) }),
			s.NoShrink(true),
			s.Align(s.Center),
			s.PaddingRight(func() float32 {
				b := bar.Get()
				gap := float32(6)
				if b.Right > 0 {
					gap = captionControlsGap
				}
				return titleBarHeaderRightPadding(b, tools, gap)
			}),
			s.Gap(6),
			s.Background(widgets.TileTray),
		).DragWindow().Children(func() {
			ui.Spacer()
			app.splitWorkspaceButton()
		})
	})

	captionInsetFor := func(paneID int) func() float32 {
		return func() float32 {
			b := bar.Get()
			if b.Right <= 0 || side.fraction() < 1 {
				return 0
			}
			app.paneTreeRev.Get()
			if topRightPaneID(layout) != paneID {
				return 0
			}
			return max(0, b.Right-paneTrayPadding-tools.space.Get())
		}
	}

	ui.Box().Key("tiled-canvas").Style(
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
		s.Background(widgets.TileTray),
		s.Padding(paneTrayPadding),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.Dynamic(func() {
			app.paneTreeRev.Get()
			if layout.ZoomedID != 0 {
				if zoomed := layout.Find(layout.ZoomedID); zoomed != nil && zoomed.IsLeaf() {
					app.renderPaneCard(zoomed, resizing, captionInsetFor(zoomed.ID))
					return
				}
				layout.ZoomedID = 0
			}
			app.renderPaneNode(layout.Root, resizing, captionInsetFor)
		})
	})
}

func (app *App) renderPaneNode(node *PaneNode, resizing func() bool, captionInsetFor func(int) func() float32) {
	if node == nil {
		return
	}
	if node.IsLeaf() {
		app.renderPaneCard(node, resizing, captionInsetFor(node.ID))
		return
	}
	branchID := node.ID
	axis := node.Axis
	ratio := ui.NewSignal(node.Ratio)

	var container ui.Element
	if axis == SplitHorizontal {
		container = ui.Row().Key(fmt.Sprintf("split-h-%d", branchID)).Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.MinWidth(0), s.MinHeight(0),
		)
	} else {
		container = ui.Column().Key(fmt.Sprintf("split-v-%d", branchID)).Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.MinWidth(0), s.MinHeight(0),
		)
	}

	container.Children(func() {
		ui.Box().Key(fmt.Sprintf("slot-a-%d", branchID)).Style(
			s.Grow(func() float32 { return ratio.Get() }),
			s.Basis(0),
			s.MinWidth(0),
			s.MinHeight(0),
			s.Overflow(s.Clip),
		).Children(func() {
			app.renderPaneNode(node.First, resizing, captionInsetFor)
		})

		app.paneSplitGutter(branchID, axis, container, ratio)

		ui.Box().Key(fmt.Sprintf("slot-b-%d", branchID)).Style(
			s.Grow(func() float32 { return 1 - ratio.Get() }),
			s.Basis(0),
			s.MinWidth(0),
			s.MinHeight(0),
			s.Overflow(s.Clip),
		).Children(func() {
			app.renderPaneNode(node.Second, resizing, captionInsetFor)
		})
	})
}

// paneSplitGutter renders the interactive 6px island gutter between two split
// children. Dragging tracks the pointer 1:1 without animation lag; double-click
// resets the split ratio to 50/50.
func (app *App) paneSplitGutter(branchID int, axis SplitAxis, container ui.Element, ratio *ui.Signal[float32]) {
	hovered := ui.NewSignal(false)
	dragging := ui.NewSignal(false)
	var lastPos float32
	var lastClick time.Time

	gutter := ui.Box().Key(fmt.Sprintf("gutter-%d", branchID)).Style(
		s.NoShrink(true),
		s.Align(s.Center),
		s.Justify(s.Center),
	)
	if axis == SplitHorizontal {
		gutter.Style(s.Width(paneGutterSize), s.Height(s.Fill), s.Cursor(s.CursorResizeEW)).Label(tr("Resize columns"))
	} else {
		gutter.Style(s.Height(paneGutterSize), s.Width(s.Fill), s.Cursor(s.CursorResizeNS)).Label(tr("Resize rows"))
	}

	gutter.OnHover(hovered.Set).OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			now := time.Now()
			if !lastClick.IsZero() && now.Sub(lastClick) < 350*time.Millisecond {
				lastClick = time.Time{}
				if app.panes.Resize(branchID, 0.5) {
					ratio.Set(0.5)
				}
				return
			}
			lastClick = now
			if axis == SplitHorizontal {
				lastPos = ev.Window.X
			} else {
				lastPos = ev.Window.Y
			}
			dragging.Set(true)
			app.paneResizing.Set(true)
		case ui.PointerMove:
			if !dragging.Peek() {
				return
			}
			bounds := container.Bounds()
			var span, pos float32
			if axis == SplitHorizontal {
				span = bounds.W - paneGutterSize
				pos = ev.Window.X
			} else {
				span = bounds.H - paneGutterSize
				pos = ev.Window.Y
			}
			delta := pos - lastPos
			lastPos = pos
			if span <= 40 || delta == 0 {
				return
			}
			next := ratio.Peek() + delta/span
			if next < paneMinRatio {
				next = paneMinRatio
			} else if next > paneMaxRatio {
				next = paneMaxRatio
			}
			if app.panes.Resize(branchID, next) {
				ratio.Set(next)
			}
		case ui.PointerRelease, ui.PointerCancel:
			if dragging.Peek() {
				dragging.Set(false)
				app.paneResizing.Set(false)
			}
		}
	}).Children(func() {
		// Subtle native pill grip visible only on hover or active drag.
		pill := ui.Box().Style(
			s.Radius(2),
			s.Background(func() s.Color {
				if dragging.Get() {
					return widgets.Accent
				}
				if hovered.Get() {
					return widgets.Border
				}
				return s.Transparent
			}),
			widgets.HoverColors,
		)
		if axis == SplitHorizontal {
			pill.Style(s.Width(2), s.Height(32))
		} else {
			pill.Style(s.Height(2), s.Width(32))
		}
	})
}

func (app *App) renderPaneCard(node *PaneNode, resizing func() bool, captionInset func() float32) {
	paneID := node.ID
	isActive := func() bool {
		app.revSignal().Get()
		return app.panes != nil && app.panes.ActiveID == paneID
	}
	isBeingDragged := func() bool {
		return app.draggingPaneID != nil && app.draggingPaneID.Get() == paneID
	}
	headerHovered := ui.NewSignal(false)
	pressedInHeader := false
	var lastHeaderClick time.Time

	card := ui.Column().Key(fmt.Sprintf("pane-%d", paneID)).Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
		s.Radius(paneCardRadius),
		s.Overflow(s.Clip),
		s.BorderWidth(1),
		s.Background(func() s.Color {
			if isBeingDragged() {
				return widgets.TileSlot
			}
			return widgets.Canvas
		}),
		s.BorderColor(func() s.Color {
			if isBeingDragged() {
				return widgets.Line
			}
			if isActive() {
				return widgets.TileFocusBorder
			}
			return widgets.Line
		}),
		s.Dynamic(func() s.Attr {
			if isBeingDragged() {
				return s.Shadow(s.BoxShadow{})
			}
			if isActive() {
				return s.Shadow(s.BoxShadow{Y: 1, Blur: 6, Spread: 0, Color: widgets.FocusShadow})
			}
			return s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Spread: 0, Color: s.RGBA(0, 0, 0, 0.03)})
		}),
		// Smooth matched-geometry glide during drag-to-reorder and split/close,
		// suppressed during live divider drags so resizing stays 1:1.
		s.Dynamic(func() s.Attr {
			if resizing() {
				return s.Attr{}
			}
			return ui.Animate(&ui.Transition{
				Match:     paneMatchKey(paneID),
				Position:  true,
				Size:      true,
				Colors:    true,
				Shadow:    true,
				Animation: widgets.SpringSmooth,
			})
		}),
	)

	// Whole card lifts off the grid when dragged from its header strip; moving
	// over another pane live-swaps them in the split tree so neighbors glide out
	// of the way immediately.
	card.DragFrom(func() any {
		if pressedInHeader || headerHovered.Peek() {
			return paneDrag{ID: paneID}
		}
		return nil
	}).
		DragStartDistance(5).
		DragLook(
			s.Opacity(0.96),
			s.Background(widgets.Canvas),
			s.Radius(paneCardRadius),
			s.BorderWidth(1),
			s.BorderColor(widgets.TileFocusBorder),
			s.Shadow(s.BoxShadow{Y: 12, Blur: 28, Spread: 2, Color: s.RGBA(0, 0, 0, 0.22)}),
		).
		OnDragging(func(active bool) {
			if active {
				app.draggingPaneID.Set(paneID)
			} else if app.draggingPaneID.Peek() == paneID {
				app.draggingPaneID.Set(0)
			}
		}).
		OnDragOver(func(src paneDrag, over bool) {
			if over && src.ID != 0 && src.ID != paneID {
				app.swapPanes(src.ID, paneID)
			}
		}).
		OnDrop(func(_ paneDrag, _ ui.Point) {
			pressedInHeader = false
			app.endPaneDrag()
		}).
		OnDragMissed(func(_ ui.Point) {
			pressedInHeader = false
			app.endPaneDrag()
		})

	card.ContextMenu(func(m *ui.Menu) { app.paneMenu(m, paneID) })
	// A context click must not switch conversations or mark a reply read.
	card.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind != ui.InputPointerDown || ev.Button != 0 || (runtime.GOOS == "darwin" && ev.Mods&ui.Ctrl != 0) {
			return
		}
		if app.panes != nil && app.panes.ActiveID != paneID {
			app.ActivatePane(paneID)
		}
	})

	card.Children(func() {
		// Hide the inner card content while this slot acts as the recessed
		// drop placeholder underneath the lifted floating preview.
		ui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.MinWidth(0),
			s.MinHeight(0),
			s.Opacity(func() float32 {
				if isBeingDragged() {
					return 0
				}
				return 1
			}),
		).Children(func() {
			// Compact 36px native pane header.
			header := ui.Row().Key(fmt.Sprintf("pane-header-%d", paneID)).Style(
				s.Height(paneHeaderHeight),
				s.NoShrink(true),
				s.Width(s.Fill),
				s.PaddingLeft(12),
				s.PaddingRight(func() float32 {
					if captionInset == nil {
						return 8
					}
					if inset := captionInset(); inset > 0 {
						return inset + captionControlsGap
					}
					return 8
				}),
				s.Align(s.Center),
				s.Gap(6),
				s.Cursor(func() s.CursorShape {
					if isBeingDragged() {
						return s.CursorGrabbing
					}
					return s.CursorGrab
				}),
			)
			header.OnHover(headerHovered.Set).OnPress(func(down bool) {
				pressedInHeader = down
			}).OnClick(func() {
				now := time.Now()
				if !lastHeaderClick.IsZero() && now.Sub(lastHeaderClick) < 350*time.Millisecond {
					lastHeaderClick = time.Time{}
					app.panes.ToggleZoom(paneID)
					app.bumpPaneTree()
					app.Bump()
					return
				}
				lastHeaderClick = now
				if app.panes.ActiveID != paneID {
					app.ActivatePane(paneID)
				}
			})

			header.Children(func() {
				ui.Dynamic(func() {
					app.track()
					t, hasThread := app.paneThread(paneID)
					agentID := app.C.CurrentAgent()
					title := tr("New Session")
					if hasThread {
						if a := model.ThreadAgent(t); a != "" {
							agentID = a
						}
						if clean := strings.Join(strings.Fields(t.Title), " "); clean != "" {
							title = clean
						}
					}
					if agentID != "" {
						widgets.AgentIcon(agentID, 14)
					}
					if node.Delegated {
						ui.Text(tr("Subtask")).Style(
							s.FontSize(10),
							s.FontWeight(500),
							s.TextColor(widgets.Muted),
							s.Background(widgets.Subtle),
							s.Radius(4),
							s.Padding(1, 5),
							s.NoShrink(true),
							s.SingleLine(true),
						)
					}
					ui.Text(title).Style(
						s.FontSize(widgets.TypeMeta),
						s.FontWeight(500),
						s.TextColor(func() s.Color {
							if hasThread || isActive() {
								return widgets.Ink
							}
							return widgets.Muted
						}),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.MinWidth(0),
					).TooltipTruncated()
					if hasThread && t.Busy {
						widgets.RunningDot(12, widgets.Accent).Key("pane-running")
					}
				})

				// Hover-reveal close button right next to the title, keeping
				// resting multi-pane canvases calm and uncluttered.
				closeBtn := widgets.Quiet().Key(fmt.Sprintf("pane-close-%d", paneID)).Style(
					s.Width(20),
					s.Height(20),
					s.Padding(0),
					s.Radius(5),
					s.Justify(s.Center),
					s.Opacity(func() float32 {
						if headerHovered.Get() && app.panes.IsMulti() {
							return 1
						}
						return 0
					}),
				).IgnoreInput(func() bool {
					return !headerHovered.Get() || !app.panes.IsMulti()
				}).Label(tr("Close pane")).Tooltip(tr("Close pane"))
				closeBtn.Children(func() { widgets.Icon("x", 12, widgets.Muted) })
				closeBtn.OnClick(func() { app.ClosePane(paneID) })

				ui.Spacer()

				// Zoom / restore button: visible on header hover when tiled,
				// and stays visible while zoomed so returning to the grid is obvious.
				isZoomed := func() bool {
					app.revSignal().Get()
					return app.panes != nil && app.panes.ZoomedID == paneID
				}
				zoomBtn := widgets.Quiet().Key(fmt.Sprintf("pane-zoom-%d", paneID)).Style(
					s.Width(24),
					s.Height(24),
					s.Padding(0),
					s.Radius(6),
					s.Justify(s.Center),
					s.Opacity(func() float32 {
						if isZoomed() || (headerHovered.Get() && app.panes != nil && app.panes.IsMulti()) {
							return 1
						}
						return 0
					}),
					s.When(isZoomed, s.Background(widgets.NavigationSelection)),
				).IgnoreInput(func() bool {
					return !isZoomed() && (!headerHovered.Get() || app.panes == nil || !app.panes.IsMulti())
				}).Label(func() string {
					if isZoomed() {
						return tr("Restore split layout")
					}
					return tr("Zoom pane")
				}).Tooltip(func() string {
					if isZoomed() {
						return tr("Restore split layout")
					}
					return tr("Zoom pane")
				})
				zoomBtn.Children(func() {
					ui.DynamicOn(isZoomed, func(z bool) {
						if z {
							widgets.Icon("apps", 13, widgets.LinkInk)
							return
						}
						widgets.Icon("picture-in-picture", 13, widgets.Muted)
					})
				})
				zoomBtn.OnClick(func() {
					app.panes.ToggleZoom(paneID)
					app.bumpPaneTree()
					app.Bump()
				})

				// Quick split right with a fresh session.
				splitBtn := widgets.Quiet().Key(fmt.Sprintf("pane-split-%d", paneID)).Style(
					s.Width(24),
					s.Height(24),
					s.Padding(0),
					s.Radius(6),
					s.Justify(s.Center),
				).Label(tr("Split pane")).Tooltip(tr("Split right · ") + ShortcutKeys(ui.Cmd, "D"))
				splitBtn.Children(func() { widgets.Icon("edit", 14, widgets.Muted) })
				splitBtn.OnClick(func() { app.SplitPane(paneID, SplitHorizontal, 0) })

				// Per-pane action menu.
				moreBtn := widgets.Quiet().Key(fmt.Sprintf("pane-more-%d", paneID)).Style(
					s.Width(24),
					s.Height(24),
					s.Padding(0),
					s.Radius(6),
					s.Justify(s.Center),
				).Label(tr("Pane actions")).Tooltip(tr("Pane actions"))
				moreBtn.Children(func() { widgets.Icon("dots", 14, widgets.Muted) })
				moreBtn.PopoverMenuButton(func(m *ui.Menu) { app.paneMenu(m, paneID) })
			})

			// Pane content body + bottom composer.
			ui.Column().Style(
				s.Grow(1),
				s.MinHeight(0),
				s.Width(s.Fill),
				s.MinWidth(0),
			).Children(func() {
				app.renderPaneBody(paneID)
			})
		})
	})
}

func (app *App) paneThread(paneID int) (model.Thread, bool) {
	if app.panes == nil {
		return model.Thread{}, false
	}
	node := app.panes.Find(paneID)
	if node == nil || !node.IsLeaf() || node.ThreadID <= 0 {
		return model.Thread{}, false
	}
	t := app.C.ThreadWithID(node.ThreadID)
	if t.ID == 0 {
		return model.Thread{}, false
	}
	return t, true
}

func (app *App) renderPaneBody(paneID int) {
	type bodyKey struct {
		active   bool
		threadID int
	}
	ui.DynamicOn(func() bodyKey {
		app.track()
		active := app.panes != nil && app.panes.ActiveID == paneID
		tid := 0
		if active {
			tid = app.C.Current().ID
		} else if t, ok := app.paneThread(paneID); ok {
			tid = t.ID
		}
		return bodyKey{active: active, threadID: tid}
	}, func(k bodyKey) {
		if k.active {
			if k.threadID == 0 {
				app.emptyPaneState("pane-empty-active", true)
			} else {
				app.MessageListCompact(app.C.Current)
			}
			app.activePaneComposer()
			return
		}

		// Secondary pane: renders its live conversation (or quiet empty state)
		// plus a matching compact bottom composer shell that activates on click.
		if k.threadID == 0 {
			app.emptyPaneState("pane-empty-idle", false)
		} else {
			unfetched := func() bool {
				app.track()
				t := app.C.ThreadWithID(k.threadID)
				return len(t.Messages) == 0 && !app.C.MirroredHistory(k.threadID)
			}
			ui.Show(unfetched, func() {
				ui.Column().Key("pane-unfetched").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(16)).Children(func() {
					ui.Dynamic(func() {
						app.track()
						t := app.C.ThreadWithID(k.threadID)
						if t.Loading {
							ui.Spinner()
							widgets.MutedText(tr("Loading conversation…"))
							return
						}
						btn := widgets.Quiet().Key("pane-load-thread").Style(widgets.HoverColors).Children(func() {
							widgets.MutedText(tr("Click to load conversation"))
						})
						btn.OnClick(func() { app.ActivatePane(paneID) })
					})
				})
			}, func() {
				app.MessageListIsolated(func() model.Thread {
					app.track()
					return app.C.ThreadWithID(k.threadID)
				})
			})
		}
		app.inactivePaneComposer(paneID, k.threadID)
	})
}

func (app *App) emptyPaneState(key string, active bool) {
	ui.Column().Key(key).Style(
		s.Grow(1),
		s.MinHeight(0),
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(8),
		s.Padding(20),
	).Children(func() {
		if id := app.C.CurrentAgent(); id != "" {
			ui.Box().Style(s.Opacity(0.55)).Children(func() {
				widgets.AgentIcon(id, 28)
			})
		}
		if proj := app.project(); proj != "" {
			ui.Text(proj).Style(s.FontSize(widgets.TypeUI), s.FontWeight(500), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
		}
		hint := tr("Click to focus this pane")
		if active {
			hint = tr("Type below to start a conversation")
		}
		ui.Text(hint).Style(s.FontSize(widgets.TypeMeta), s.TextColor(widgets.Faint), s.TextAlign(s.Center))
	})
}

func (app *App) activePaneComposer() {
	type composerKey struct {
		thread     int
		project    string
		agent      string
		profile    string
		profileSig string
		fontSize   float32
		mode       composerMode
	}
	ui.DynamicOn(func() composerKey {
		app.track()
		b, inBot := app.workspaceBot()
		inBot = inBot && !app.C.Current().IsDelegatedRun()
		return composerKey{
			thread:     app.C.Current().ID,
			project:    app.C.State().Cwd,
			agent:      app.C.CurrentAgent(),
			profile:    app.C.CurrentProfileID(),
			profileSig: app.composerProfileSignature(),
			fontSize:   widgets.DesktopMessageFontSize(),
			mode:       composerMode{im: inBot, group: len(b.Members) > 0},
		}
	}, func(key composerKey) { app.composerArea(key.mode) })
}

// inactivePaneComposer renders the restrained rounded composer card at the foot
// of an inactive tiled pane with the exact same vertical metrics as the active
// tiled composer so switching panes causes zero vertical jumping.
func (app *App) inactivePaneComposer(paneID, threadID int) {
	ui.Box().Style(s.Width(s.Fill), s.Padding(4, 8, 8, 8), s.NoShrink(true)).Children(func() {
		fontSize := widgets.DesktopComposerFontSize(widgets.DesktopMessageFontSize())
		lineHeight := fontSize * 1.6
		box := ui.ButtonBase().Key(fmt.Sprintf("pane-composer-idle-%d", paneID)).Style(
			s.Direction(s.Vertical),
			s.Align(s.Start),
			s.Width(s.Fill),
			s.MinWidth(0),
			s.Background(widgets.Subtle),
			s.BorderWidth(1),
			s.BorderColor(widgets.Line),
			s.Radius(12),
			s.Padding(9, 10, 7, 10),
			s.Gap(6),
			s.Cursor(s.CursorText),
			s.Hover(s.BorderColor(widgets.Border)),
			widgets.HoverColors,
		).Label(tr("Focus pane composer"))
		box.OnClick(func() { app.ActivatePane(paneID) })
		box.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(lineHeight), s.Align(s.Center), s.MinWidth(0)).Children(func() {
				ui.Dynamic(func() {
					app.track()
					text := tr("Message… / Commands · @ Files")
					color := widgets.Faint
					if threadID > 0 {
						if t := app.C.ThreadWithID(threadID); t.ID != 0 {
							if d := strings.TrimSpace(t.Draft); d != "" {
								text = strings.Join(strings.Fields(d), " ")
								color = widgets.Ink
							} else if t.Busy {
								text = platformShortcutText(tr("Enter to queue, ⌘Enter to steer now"))
							}
						}
					}
					ui.Text(text).Style(
						s.FontSize(fontSize),
						s.TextColor(color),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.MinWidth(0),
					)
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Align(s.Center), s.Gap(2), s.MinWidth(0)).Children(func() {
				ui.Box().Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					widgets.Icon("plus", 14, widgets.Muted)
				})
				ui.Dynamic(func() {
					app.track()
					agentID := app.C.CurrentAgent()
					if threadID > 0 {
						if t := app.C.ThreadWithID(threadID); t.ID != 0 {
							if a := model.ThreadAgent(t); a != "" {
								agentID = a
							}
						}
					}
					if agentID != "" {
						ui.Box().Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
							widgets.AgentIcon(agentID, 14)
						})
					}
					controls := app.C.CurrentAgentControls()
					modelText := controls.ModelLabel(controls.Model())
					if modelText == "" {
						modelText = model.AgentName(agentID)
					}
					ui.Text(modelText).Style(
						s.FontSize(widgets.TypeCaption),
						s.FontWeight(500),
						s.TextColor(widgets.Muted),
						s.SingleLine(true),
						s.Ellipsis("…"),
						s.MinWidth(0),
						s.PaddingX(4),
					)
					if effort := textutil.FirstNonEmpty(controls.Effort(), ""); effort != "" {
						ui.Text(tr(effort)).Style(
							s.FontSize(widgets.TypeCaption),
							s.TextColor(widgets.Faint),
							s.SingleLine(true),
							s.PaddingX(4),
						)
					}
				})
				ui.Spacer()
				ui.Box().Style(
					s.Width(24),
					s.Height(24),
					s.Radius(12),
					s.Background(widgets.Chosen),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.NoShrink(true),
				).Children(func() {
					widgets.Icon("arrow-up", 13, widgets.Muted)
				})
			})
		})
	})
}

func (app *App) alternateAgents() []string {
	current := app.C.CurrentAgent()
	avail := app.C.AvailableAgents()
	var out []string
	for _, id := range avail {
		if id != "" && id != current {
			out = append(out, id)
		}
	}
	return out
}

func (app *App) alternateReviewAgent() string {
	if alts := app.alternateAgents(); len(alts) > 0 {
		return alts[0]
	}
	return ""
}

// CrossReviewInSplitPane opens a split pane right beside the current
// conversation, switches it to another enabled Agent, and stages an
// independent read-only cross-review prompt linked to the source thread.
func (app *App) CrossReviewInSplitPane(paneID int) {
	app.CrossReviewInSplitPaneWith(paneID, app.alternateReviewAgent())
}

// CrossReviewInSplitPaneWith opens a split pane with targetAgent and stages an
// independent read-only cross-review prompt linked to the current conversation.
func (app *App) CrossReviewInSplitPaneWith(paneID int, targetAgent string) {
	if targetAgent == "" {
		return
	}
	cur := app.C.Current()
	ref := app.C.ThreadRef(cur)
	title := strings.TrimSpace(cur.Title)
	if paneID == 0 {
		app.SplitActivePane(SplitHorizontal, 0)
	} else {
		app.SplitPane(paneID, SplitHorizontal, 0)
	}
	app.C.SelectThreadAgent(targetAgent)
	prompt := tr("Independently review the current uncommitted changes for bugs, edge cases, and regressions (read-only first, do not edit files yet).")
	if cur.ID != 0 && ref.Valid() {
		if title == "" {
			title = tr("Conversation")
		}
		prompt = model.ReferenceText(ref, title) + " " + prompt
		app.C.PrefetchReference(ref)
	}
	app.C.RememberDraft(prompt)
	app.focusComposer = true
	app.Bump()
}

// The workspace toolbar and the single chat page use the active pane (ID 0).
func (app *App) splitPaneItems(m *ui.Menu, paneID int) {
	split := func(axis SplitAxis) {
		if paneID == 0 {
			app.SplitActivePane(axis, 0)
		} else {
			app.SplitPane(paneID, axis, 0)
		}
	}
	m.Item(tr("Split right")).OnClick(func() { split(SplitHorizontal) })
	m.Item(tr("Split down")).OnClick(func() { split(SplitVertical) })
	alts := app.alternateAgents()
	if len(alts) == 1 {
		alt := alts[0]
		m.Item(fmt.Sprintf(tr("Cross-review in split pane (%s)"), model.AgentName(alt))).OnClick(func() {
			app.CrossReviewInSplitPaneWith(paneID, alt)
		})
	} else if len(alts) > 1 {
		m.Submenu(tr("Cross-review in split pane"), func(sub *ui.Menu) {
			for _, alt := range alts {
				alt := alt
				sub.Item(model.AgentName(alt)).OnClick(func() {
					app.CrossReviewInSplitPaneWith(paneID, alt)
				})
			}
		})
	}
	if len(app.C.AvailableAgents()) >= 2 {
		m.Item(tr("Compare agents side by side…")).OnClick(app.OpenCompareAgents)
	}
}

// A secondary click doesn't focus the pane. Only switch conversations when
// a command that acts on the current conversation is actually chosen.
func (app *App) paneAction(paneID int, run func()) func() {
	return func() {
		if paneID != 0 && app.panes.ActiveID != paneID {
			if !app.panes.Find(paneID).IsLeaf() {
				return
			}
			app.ActivatePane(paneID)
		}
		run()
	}
}

func (app *App) paneGridItems(m *ui.Menu, paneID int) {
	m.Item(tr("2 columns")).OnClick(app.paneAction(paneID, func() { app.ApplyPaneGrid(1, 2) }))
	m.Item(tr("2×2 grid")).OnClick(app.paneAction(paneID, func() { app.ApplyPaneGrid(2, 2) }))
	m.Item(tr("2×4 workspace")).OnClick(app.paneAction(paneID, func() { app.ApplyPaneGrid(2, 4) }))
}

func (app *App) paneMenu(m *ui.Menu, paneID int) {
	app.splitPaneItems(m, paneID)
	m.Separator()
	m.Item(tr("New session in pane")).OnClick(app.paneAction(paneID, app.newThread))
	if app.panes != nil && app.panes.IsMulti() {
		zoomLabel := tr("Zoom pane")
		if app.panes.ZoomedID == paneID {
			zoomLabel = tr("Restore split layout")
		}
		m.Item(zoomLabel).OnClick(app.paneAction(paneID, func() {
			app.panes.ToggleZoom(paneID)
			app.bumpPaneTree()
			app.Bump()
		}))
	}
	m.Separator()
	app.paneGridItems(m, paneID)
	if app.panes != nil && app.panes.IsMulti() {
		m.Item(tr("Single pane")).OnClick(app.paneAction(paneID, app.ResetSinglePane))
		m.Separator()
		m.Item(tr("Close pane")).Danger().OnClick(func() { app.ClosePane(paneID) })
	}
}

// splitWorkspaceButton is shown in the header bar to enter or switch tiled
// multi-pane workspace layouts in one click.
func (app *App) splitWorkspaceButton() {
	b := widgets.ToolButton("apps", tr("Split workspace")).Key("split-workspace").
		Tooltip(tr("Split workspace · ") + ShortcutKeys(ui.Cmd, "D"))
	b.PopoverMenuButton(func(m *ui.Menu) {
		app.splitPaneItems(m, 0)
		m.Separator()
		app.paneGridItems(m, 0)
		if app.panes != nil && app.panes.IsMulti() {
			m.Separator()
			m.Item(tr("Single pane")).OnClick(func() { app.ResetSinglePane() })
		}
	})
}
