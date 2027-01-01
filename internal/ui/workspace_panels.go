package desktopui

import (
	"math"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

const (
	paneToggleSize      = 32
	paneToggleInset     = 12
	compactTopBarHeight = 40
	captionControlsGap  = 4
)

// A pane slides through the window edge at its natural width. Only its
// visibility animates, so a resize or a divider drag still takes effect
// on the very next frame.
type workspacePane struct {
	open     *ui.Memo[bool]
	progress *ui.Animated
	dragging *ui.Signal[bool]
	width    *ui.Memo[float32] // content width
	space    *ui.Memo[float32] // visible width, including the divider
}

func newWorkspacePane(open func() bool) workspacePane {
	visible := ui.NewMemo(open)
	progress := ui.AnimateTo(func() float32 {
		if visible.Get() {
			return 1
		}
		return 0
	}, widgets.SpringPane)
	return workspacePane{open: visible, progress: progress, dragging: ui.NewSignal(false)}
}

func (app *App) workspacePanels() (side, tools workspacePane) {
	ctx := ui.Current()
	reveal := func(width, progress float32) float32 {
		// Keep the exact width at rest, including fractional divider drags.
		if progress == 0 || progress == 1 {
			return width * progress
		}
		scale := ctx.Scale().Get() * ctx.Zoom()
		return min(width, float32(math.Round(float64(width*progress*scale)))/scale)
	}
	tools = newWorkspacePane(func() bool {
		app.revSignal().Get()
		return app.Panel().Visible || app.AgentPanelVisible()
	})
	// At small sizes the two panes exchange places. Decide this from
	// their preferred widths, never the space taken by a moving divider.
	room := func() float32 { return max(0, ctx.Size().Get().Width-minChatWidth-minPanelWidth-1) }
	app.compactPanels = ui.NewMemo(func() bool {
		return tools.open.Get() && room() < app.sidebarSize()+1
	})
	side = newWorkspacePane(app.sidebarVisible)
	side.width = ui.NewMemo(app.sidebarSize)
	side.space = ui.NewMemo(func() float32 {
		full := side.width.Get() + 1
		// A large window resize can cross the threshold in one frame.
		// Leave enough space for the tools already on screen.
		return min(reveal(full, side.progress.Get()), room()+reveal(full, 1-tools.progress.Get()))
	})
	tools.width = ui.NewMemo(func() float32 {
		app.revSignal().Get()
		occupied := side.space.Get()
		// A compact swap already makes room by sliding the other pane
		// away. Keep the incoming panel's text at its final line length.
		if full := side.width.Get() + 1; room() < full {
			occupied = max(0, occupied-reveal(full, 1-tools.progress.Get()))
		}
		available := ctx.Size().Get().Width - 1 - occupied
		width := app.panelWidth
		if width <= 0 {
			width = 460
		}
		return min(width, max(available/3, available-minChatWidth))
	})
	tools.space = ui.NewMemo(func() float32 {
		return reveal(tools.width.Get()+1, tools.progress.Get())
	})
	return side, tools
}

func (p workspacePane) fraction() float32 {
	return min(1, p.space.Get()/(p.width.Get()+1))
}

func (p workspacePane) resizing() bool {
	return p.dragging.Get() || !p.progress.Settled()
}

func (p workspacePane) render(leading bool, content func()) {
	// Keep the same tree on a reversal. On the way out it must release
	// keyboard focus and leave the accessibility tree immediately.
	closed := func() bool { return !p.open.Get() }
	ui.Show(func() bool { return p.open.Get() || p.progress.Get() > 0 }, func() {
		full := func() float32 { return p.width.Get() + 1 } // include the divider
		offset := func() float32 { return p.space.Get() - full() }
		margin := s.MarginRight(offset)
		if leading {
			margin = s.MarginLeft(offset)
		}
		ui.Row().Style(s.Width(full), margin, s.NoShrink(true), s.Height(s.Fill)).
			IgnoreInput(closed).AccessHidden(closed).Children(content)
	})
}

func platformTitleBarHeight() int {
	if runtime.GOOS == "darwin" {
		return desktopTopBarHeight
	}
	return compactTopBarHeight
}

func titleBarHeight(bar ui.TitleBar) float32 {
	if bar.Right > 0 {
		return max(compactTopBarHeight, bar.Height)
	}
	return max(desktopTopBarHeight, bar.Height)
}

func titleBarLeftInset(bar ui.TitleBar) float32 {
	if bar.Left > 0 {
		return max(bar.Left, 52) + 26
	}
	return paneToggleInset
}

func titleBarRightInset(bar ui.TitleBar) float32 {
	if bar.Right > 0 {
		return bar.Right + captionControlsGap
	}
	return paneToggleInset
}

func titleBarHeaderRightPadding(bar ui.TitleBar, tools workspacePane, gap float32) float32 {
	base := paneToggleInset + (paneToggleSize+gap)*(1-tools.fraction())
	if bar.Right > 0 {
		if needed := titleBarRightInset(bar) + paneToggleSize + gap - tools.space.Get(); needed > base {
			return needed
		}
	}
	return base
}

// The toggles live above the title bars, so they remain reachable while
// the panes move, including when the sidebar passes the traffic lights.
func (app *App) sidebarToggle(side workspacePane) {
	bar := ui.Current().TitleBar()
	ui.DynamicOn(side.open.Get, func(open bool) {
		label, key := tr("Show sidebar"), "show-sidebar"
		if open {
			label, key = tr("Hide sidebar"), "hide-sidebar"
		}
		widgets.ToolButton("layout-sidebar", label).Key(key).Style(
			s.Position(s.Absolute),
			s.Top(func() float32 {
				b := bar.Get()
				closedTop := (titleBarHeight(b) - paneToggleSize) / 2
				if b.Left == 0 && b.Right > 0 {
					// Align vertically with the 34px New thread row at y=6..40 when open.
					openTop := paneTrayPadding + (34-paneToggleSize)/2
					return closedTop + (openTop-closedTop)*side.fraction()
				}
				return closedTop
			}),
			s.Left(func() float32 {
				x := titleBarLeftInset(bar.Get())
				return x + (side.width.Get()-paneToggleInset-paneToggleSize-x)*side.fraction()
			}),
		).OnClick(func() {
			app.toggleSidebar()
			app.Bump()
		})
	})
}

func (app *App) rightPanelAndToggle(side, tools workspacePane) {
	bar := ui.Current().TitleBar()
	// A generated page can move back into the conversation before its
	// pane has slid out. Keep the last presentation until the slide ends
	// so neither the workspace chooser nor its toggle flashes behind it.
	var preview bool
	showPreview := ui.NewMemo(func() bool {
		if tools.open.Get() || tools.progress.Get() == 0 {
			preview = app.AgentPanelVisible()
		}
		return preview
	})
	tools.render(false, func() {
		app.rightPanel(app.Panel(), tools, showPreview)
	})
	ui.Show(func() bool {
		app.revSignal().Get()
		return !showPreview.Get() && (!app.inTiledMode() || side.fraction() < 1 || tools.open.Get())
	}, func() {
		ui.DynamicOn(tools.open.Get, func(open bool) {
			label, key, hint := tr("Show right panel"), "show-panel", tr("Show right panel · ")
			if open {
				label, key, hint = tr("Hide right panel"), "hide-panel", tr("Hide right panel · ")
			}
			widgets.ToolButton("layout-sidebar-right", label).Key(key).Tooltip(hint+ShortcutKeys(ui.Cmd|ui.Alt, "B")).
				Style(
					s.Position(s.Absolute),
					s.Right(func() float32 { return titleBarRightInset(bar.Get()) }),
					s.Top(func() float32 {
						b := bar.Get()
						top := (titleBarHeight(b) - paneToggleSize) / 2
						app.revSignal().Get()
						if app.inTiledMode() && !open {
							return top + side.tiledBarOffset(b)
						}
						return top
					}),
				).OnClick(func() {
				if open {
					app.HidePanel(app.Panel())
				} else {
					app.openPanel(app.Panel())
				}
			})
		})
	})
}
