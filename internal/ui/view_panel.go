package desktopui

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"miya/internal/chat/model"
	"miya/internal/fsutil"
	phoneproxy "miya/internal/phone/proxy"
	projectaccess "miya/internal/project/access"
	projectfiles "miya/internal/project/files"
	"miya/internal/runtime/tracker"
	webservice "miya/internal/runtime/web"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// The desktop workspace shares one tab strip across its conversations.
type surfaceKind int

const (
	surfaceBrowser surfaceKind = iota
	SurfaceTerminal
	SurfaceFiles
	surfaceDiff
	SurfaceRuntime
)

var surfaceKinds = []surfaceKind{surfaceBrowser, SurfaceTerminal, SurfaceFiles, surfaceDiff, SurfaceRuntime}

func (k surfaceKind) label() string {
	return [...]string{tr("Browser"), tr("Terminal"), tr("Files"), tr("Git"), tr("Background tasks")}[k]
}

func (k surfaceKind) icon() string {
	return [...]string{"globe", "terminal-2", "folder", "git-branch", "stack-2"}[k]
}

func (k surfaceKind) description() string {
	return [...]string{tr("Open a local app or URL"), tr("Open a terminal in this workspace"), tr("Browse and read workspace files"), tr("Review file changes"), tr("View this conversation's tasks, processes, and services")}[k]
}

// Browsers and terminals open as many tabs as asked; the files and the
// review are one tab each.
func (k surfaceKind) single() bool {
	return k == SurfaceFiles || k == surfaceDiff || k == SurfaceRuntime
}

func (k surfaceKind) conversationOwned() bool {
	return k == surfaceBrowser || k == SurfaceTerminal
}

type PanelSurface struct {
	RuntimeData    *tracker.ConversationRuntime
	runtimeLoading bool
	runtimeErr     string
	RuntimeRef     model.ThreadRef
	RuntimeAt      time.Time
	Id             int
	Kind           surfaceKind
	closed         bool
	suppressFocus  bool
	gitView        int

	web           *mygo.WebView
	address       string
	loaded        string
	webErr        string
	webProxy      *phoneproxy.PhoneFileProxy
	webGeneration int

	// Terminal and browser tabs are visible throughout the workspace, but
	// panel tools can only access tabs belonging to their conversation.
	ownerThread int
	openedIn    string

	Term     *panelTerminal
	termErr  string
	Starting bool
}

type fileEditor struct {
	State   *editor.State
	err     string
	loading bool
	Preview bool
	saveErr string
	saving  bool
	// image is the picture an image file previews as; an SVG's is parsed
	// again from its text each time the preview opens.
	image ui.ImageSource
	html  *PanelSurface
}

// svgPreview parses an SVG's text for the preview, nil when it is not a
// valid SVG of a size.
func svgPreview(text string) ui.ImageSource {
	s, err := ui.ParseSVG([]byte(text))
	if err != nil {
		return nil
	}
	if w, h := ui.ImageSize(s); w <= 0 || h <= 0 {
		return nil
	}
	return s
}

type panelState struct {
	Visible  bool
	Surfaces []*PanelSurface
	Active   int
	Project  *panelProject
	projects map[string]*panelProject
}

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// A project keeps its file tree, unsaved buffers and review selection when
// the conversation switches to a different project.
type panelProject struct {
	Cwd      string
	lastBusy bool

	Selected string
	expanded map[string]bool
	dirs     map[string][]projectfiles.FileEntry
	dirErr   map[string]string
	loading  map[string]int
	dirLoad  int
	newFile  *newFileDraft
	Editors  map[string]*fileEditor
	tree     ui.ListState

	Changes        widgets.GitChangesState
	diffGen        int
	worktrees      worktreesViewState
	worktreeAction widgets.GitWorktreeActionState
}

func newPanelProject(cwd string) *panelProject {
	return &panelProject{
		Cwd:      cwd,
		expanded: map[string]bool{},
		dirs:     map[string][]projectfiles.FileEntry{},
		dirErr:   map[string]string{},
		loading:  map[string]int{},
		Editors:  map[string]*fileEditor{},
	}
}

func (p *panelState) find(kind surfaceKind) *PanelSurface {
	for _, s := range p.Surfaces {
		if s.Kind == kind {
			return s
		}
	}
	return nil
}

// Panel returns the workspace's right panel with the current project's views.
func (app *App) Panel() *panelState {
	if app.panel == nil {
		app.panel = &panelState{Active: -1, projects: map[string]*panelProject{}}
	}
	p := app.panel
	cwd := app.C.State().Cwd
	if p.Project != nil && p.Project.Cwd == cwd {
		return p
	}
	if p.Project != nil {
		p.Project.closeFilePreviews()
	}
	project := p.projects[cwd]
	if project == nil {
		project = newPanelProject(cwd)
		p.projects[cwd] = project
	}
	p.Project = project
	if p.find(SurfaceFiles) != nil {
		app.loadDir(project, "")
		for rel := range project.dirs {
			if rel != "" {
				app.loadDir(project, rel)
			}
		}
	}
	if p.find(surfaceDiff) != nil {
		app.refreshDiff(project)
	}
	return p
}

// adoptDraftPanel gives tabs opened in this project's draft to the conversation it starts.
func (app *App) adoptDraftPanel(cwd string, id int) {
	if app.panel == nil {
		return
	}
	for _, s := range app.panel.Surfaces {
		if s.ownerThread == 0 && s.openedIn == cwd && s.Kind.conversationOwned() {
			s.ownerThread = id
		}
	}
}

func (app *App) openPanel(p *panelState) {
	p.Visible = true
}

func (app *App) HidePanel(p *panelState) {
	p.Visible = false
}

func (app *App) closePanels() {
	app.terminalInput.leave()
	if p := app.panel; p != nil {
		for _, project := range p.projects {
			project.closeFilePreviews()
		}
		for _, s := range p.Surfaces {
			closeSurfaceResources(s)
		}
		app.panel = nil
	}
}

func closeSurfaceResources(s *PanelSurface) {
	s.closed = true
	if s.webProxy != nil {
		s.webProxy.Close()
		s.webProxy = nil
	}
	if s.Term != nil {
		t := s.Term
		s.Term = nil
		go t.Close()
	}
	if s.web != nil {
		s.web.Destroy()
		s.web = nil
	}
}

func (app *App) openSurface(p *panelState, k surfaceKind) {
	app.openSurfaceWithFocus(p, k, true)
}

func (app *App) openSurfaceWithFocus(p *panelState, k surfaceKind, autoFocus bool) {
	app.openPanel(p)
	if k.single() {
		for i, s := range p.Surfaces {
			if s.Kind == k {
				p.Active = i
				if k == surfaceDiff {
					s.gitView = 0
					app.refreshDiff(p.Project)
				}
				return
			}
		}
	}
	app.nextSurface++
	s := &PanelSurface{Id: app.nextSurface, Kind: k, suppressFocus: !autoFocus}
	p.Surfaces = append(p.Surfaces, s)
	p.Active = len(p.Surfaces) - 1
	switch k {
	case surfaceBrowser, SurfaceTerminal:
		s.ownerThread, s.openedIn = app.C.State().Active(), p.Project.Cwd
		if k == surfaceBrowser {
			app.startBrowser(s)
		} else {
			app.startTerminal(s, s.openedIn)
		}
	case SurfaceFiles:
		app.loadDir(p.Project, "")
	case surfaceDiff:
		app.refreshDiff(p.Project)
	}
}

func (app *App) closeSurface(p *panelState, i int) {
	if i < 0 || i >= len(p.Surfaces) {
		return
	}
	if p.Surfaces[i].Kind == SurfaceFiles {
		p.Project.closeFilePreviews()
	}
	closeSurfaceResources(p.Surfaces[i])
	p.Surfaces = append(p.Surfaces[:i:i], p.Surfaces[i+1:]...)
	switch {
	case p.Active >= len(p.Surfaces):
		p.Active = len(p.Surfaces) - 1
	case p.Active > i:
		p.Active--
	}
}

func (app *App) surfaceLabel(p *panelState, s *PanelSurface) (label, symbol string) {
	label, symbol = s.Kind.label(), s.Kind.icon()
	switch s.Kind {
	case SurfaceFiles:
		if p.Project.Selected != "" {
			label, symbol = path.Base(p.Project.Selected), "file"
		}
	case SurfaceTerminal:
		if s.openedIn != "" {
			label = filepath.Base(s.openedIn)
		}
	case surfaceBrowser:
		if u, err := url.Parse(s.loaded); err == nil && u.Host != "" {
			label = u.Host
		}
	}
	return label, symbol
}

func (p *panelState) Dirty(s *PanelSurface) bool {
	if s.Kind != SurfaceFiles {
		return false
	}
	for _, ed := range p.Project.Editors {
		if ed.State != nil && ed.State.Buffer.Modified() {
			return true
		}
	}
	return false
}

// rightPanel is the panel beside the conversation, with a divider that
// resizes it.
func (app *App) rightPanel(p *panelState) {
	c := ui.Current()
	if app.panelWidth <= 0 {
		app.panelWidth = 460
	}
	// Any turn in the project may have changed its files.
	busy := app.C.ProjectBusy(p.Project.Cwd)
	if p.Project.lastBusy && !busy {
		app.workspaceChanged(p)
	}
	p.Project.lastBusy = busy

	// The panel fades in as it opens; its place and width follow the
	// divider at once, so nothing of it lags a drag.
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	divider := ui.Box().Key("panel-divider").Style(style.Width(5), style.Height(style.Fill), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Label(tr("Resize right panel")).Transition(widgets.PaneFadeIn)
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	if dx, _, ok := divider.Dragged(); ok {
		app.panelWidth = min(max(app.panelWidth-dx, 320), 960)
	}
	divider.Children(func() {
		color := widgets.Line
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
		if divider.Hovered() || divider.Dragging() {
			color = widgets.Muted
		}
		ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Margin(0, 0, 0, 4), style.Background(color))
	})
	// TODO(mygo 1.0): .Width(app.panelWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("right-panel").Style(style.Width(app.panelWidth), style.NoShrink(true), style.Height(style.Fill), style.Background(widgets.Side), style.Overflow(style.Clip)).Transition(widgets.PaneFadeIn).Children(func() {
		app.panelHeader(p)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.Active < 0 || p.Active >= len(p.Surfaces) {
			ui.Column().Key("surface:chooser").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Transition(widgets.CrossFade).Children(func() {
				app.panelChooser(p)
			})
			return
		}
		s := p.Surfaces[p.Active]
		// A tab crosses to the next. A browser's page is a view of the
		// system's, drawn over the window, which cannot fade: it shows and
		// goes at once.
		surface := ui.Column().Key(fmt.Sprint("surface:", s.Id)).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
		if s.Kind != surfaceBrowser {
			surface.Transition(widgets.CrossFade)
		}
		surface.Children(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			c := c.Key(s.Id)
			switch s.Kind {
			case surfaceBrowser:
				app.browserView(c, s)
			case SurfaceTerminal:
				app.terminalView(c, s)
			case SurfaceFiles:
				app.filesView(c.Key(p.Project.Cwd), p.Project)
			case surfaceDiff:
				app.gitSurface(c.Key(p.Project.Cwd), p.Project, s)
			case SurfaceRuntime:
				app.runtimeSurface(c, p, s)
			}
		})
	})
}

func (app *App) workspaceChanged(p *panelState) {
	app.forceRefreshRepoStatus(p.Project.Cwd)
	if p.find(surfaceDiff) != nil {
		app.refreshDiff(p.Project)
	}
	for rel := range p.Project.dirs {
		app.loadDir(p.Project, rel)
	}
}

func (app *App) panelHeader(p *panelState) {
	c := ui.Current()
	ui.Row().Style(style.Height(56), style.NoShrink(true), style.Align(style.Center), style.Gap(6), style.Padding(0, 14, 0, 10)).DragWindow().Children(func() {
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0)).Key("tabs").Scrollbars(false).Label(tr("Right panel tabs")).Children(func() {
			ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, s := range p.Surfaces {
					// Tabs opened grow in, those closed collapse, and the
					// rest slide over.
					// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
					ui.Box().Key(fmt.Sprint("tab:", s.Id)).Transition(widgets.RowMotion).Children(func() {
						// TODO(mygo 1.0): panelTab no longer takes a context: give the key to the element it makes with .Key
						app.panelTab(p, i, s)
					})
				}
			})
		})
		if len(p.Surfaces) > 0 {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			add := widgets.ToolButton(c.Key("add-surface"), "plus", tr("Add panel tab"))
			add.PopoverMenuButton(func(m *ui.Menu) {
				for _, k := range surfaceKinds {
					item := m.Item(k.label())
					if k.single() && p.find(k) != nil {
						item.Checked(true)
					}
					if item.Chosen() {
						app.openSurface(p, k)
					}
				}
			})
		}
		if widgets.ToolButton(c.Key("hide-panel"), "layout-sidebar-right", tr("Hide right panel")).Tooltip(tr("Hide right panel · ") + ShortcutKeys(ui.Cmd|ui.Alt, "B")).Clicked() {
			app.HidePanel(p)
		}
	})
}

func (app *App) panelTab(p *panelState, i int, s *PanelSurface) {
	active := i == p.Active
	label, symbol := app.surfaceLabel(p, s)
	tab := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(6), style.Height(28), style.MinWidth(100), style.MaxWidth(176), style.Padding(0, 8, 0, 8), style.Radius(6)).Label(label)
	if s.Kind == SurfaceTerminal && s.openedIn != "" {
		tab.Label(s.Kind.label() + " · " + s.openedIn).Tooltip(s.openedIn)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		tab.Background(widgets.Chosen)
	} else if tab.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		tab.Background(widgets.Hover)
	}
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	tab.Transition(widgets.HoverColors)
	tab.Children(func() {
		widgets.Icon(symbol, 13, widgets.Muted)
		color := widgets.Muted
		if active {
			color = widgets.Ink
		}
		ui.Text(label).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12), style.TextColor(color))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.Dirty(s) {
			ui.Box().Key("dirty").Style(style.Width(7), style.Height(7), style.Radius(4), style.NoShrink(true), style.Background(style.Hex("#e0a030"))).Tooltip(tr("Unsaved changes. Press ⌘S to save."))
		}
		x := ui.ButtonBase().Key("close").Style(style.Width(16), style.Height(16), style.NoShrink(true), style.Radius(4), style.Justify(style.Center), style.Align(style.Center)).Label(tr("Close") + label)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if x.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			x.Background(widgets.Chosen)
		}
		x.Transition(widgets.HoverColors)
		x.Children(func() { widgets.Icon("x", 10, widgets.Muted) })
		x.OnClick(func() { app.closeSurface(p, i) })
	})
	// TODO(mygo 1.0): this handler changes p.Active, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	tab.OnClick(func() {
		p.Active = i
	})
}

func (app *App) panelChooser(p *panelState) {
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center), style.Padding(20, 20, 32, 20)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(360), style.Gap(16)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Padding(0, 4, 0, 4)).Children(func() {
				ui.Text(tr("Open a panel")).Style(style.FontSize(15), style.FontWeight(600))
				ui.Text(tr("Choose what to show in the right panel")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
			})
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				for _, k := range surfaceKinds {
					// TODO(mygo 1.0): surfaceCard no longer takes a context: give the key to the element it makes with .Key
					app.surfaceCard(p, k)
				}
			})
		})
	})
}

func (k surfaceKind) shortcutHint() string {
	if k == SurfaceTerminal {
		return ShortcutKeys(ui.Cmd|ui.Shift, "T")
	}
	return ""
}

func (app *App) surfaceCard(p *panelState, k surfaceKind) {
	card := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Align(style.Center), style.Gap(12), style.Padding(11, 12), style.Radius(10), style.BorderWidth(1), style.BorderColor(widgets.Line), style.Background(widgets.Panel), style.Cursor(style.CursorPointer)).Label(k.label())
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case card.Pressed():
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		card.Background(widgets.Pressed).BorderColor(widgets.Border)
	case card.Hovered():
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		card.Background(widgets.Canvas).BorderColor(widgets.Border)
	}
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	card.Transition(widgets.HoverColors)
	card.Children(func() {
		ui.Row().Style(style.Width(34), style.Height(34), style.NoShrink(true), style.Radius(8), style.Background(widgets.Subtle), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			widgets.Icon(k.icon(), 17, widgets.Ink)
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(k.label()).Style(style.FontSize(13), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(k.description()).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.MaxLines(2))
		})
		if hint := k.shortcutHint(); hint != "" {
			ui.Text(hint).Style(style.FontSize(11), style.TextColor(widgets.Faint), style.FontFeatures("tnum"), style.NoShrink(true))
		} else {
			widgets.Icon("chevron-right", 14, widgets.Faint)
		}
	})
	card.OnClick(func() {
		app.openSurface(p, k)
	})
}

func panelMessage(title, detail string) {
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6), style.Padding(24)).Children(func() {
		ui.Text(title).Style(style.FontWeight(500))
		if detail != "" {
			ui.Text(detail).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.TextAlign(style.Center))
		}
	})
}

func panelBar(fn func()) {
	ui.Row().Style(style.Height(38), style.NoShrink(true), style.Padding(0, 10), style.Gap(4), style.Align(style.Center), style.BorderColor(widgets.Line), style.BorderWidth(0, 0, 1, 0)).Children(fn)
}

func (app *App) startBrowser(s *PanelSurface) {
	w := app.hostWindow()
	if w == nil {
		s.webErr = tr("The browser requires an app window")
		return
	}
	web, err := w.NewWebView(mygo.WebViewOptions{BackgroundColor: "#ffffff"})
	if err != nil {
		s.webErr = err.Error()
		return
	}
	s.web = web
}

func (app *App) navigate(s *PanelSurface) {
	target := BrowserURL(s.address)
	if target == "" || s.web == nil {
		return
	}
	s.address, s.loaded = target, target
	if app.C.RemoteHost() {
		app.navigateRemoteBrowser(s, target, webservice.Service{})
		return
	}
	s.webErr = ""
	if err := s.web.Page().LoadURL(target); err != nil {
		s.webErr = err.Error()
	}
}

func (app *App) browserView(s *PanelSurface) {
	c := ui.Current()
	ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		panelBar(func() {
			if s.web != nil {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				if widgets.ToolButton(c.Key("back"), "arrow-left", tr("Back")).Clicked() {
					s.web.Page().GoBack()
				}
				if widgets.ToolButton(c.Key("forward"), "arrow-right", tr("Forward")).Clicked() {
					s.web.Page().GoForward()
				}
				if widgets.ToolButton(c.Key("reload"), "refresh", tr("Reload")).Clicked() {
					s.web.Page().Reload()
				}
			}
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.address in a *ui.Signal and pass it
			in := ui.TextInput(&s.address).Placeholder(tr("Enter a URL or localhost port")).Key("address").Label(tr("Address")).Style(style.Grow(1), style.FontSize(12))
			if !s.suppressFocus && s.loaded == "" {
				in.AutoFocus()
			}
			in.OnSubmit(func() {
				app.navigate(s)
			})
		})
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case s.webErr != "":
			panelMessage(tr("Browser unavailable"), s.webErr)
		case s.web != nil:
			ui.WebView(s.web).Style(style.Grow(1))
		}
	})
}

func (app *App) terminalView(s *PanelSurface) {
	restart := func(title, detail string) {
		ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(24)).Children(func() {
			ui.Text(title).Style(style.FontWeight(500))
			if detail != "" {
				ui.Text(detail).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.TextAlign(style.Center))
			}
			// TODO(mygo 1.0): this handler changes s.Term, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(tr("Restart")).Key("restart").OnClick(func() {
				if s.Term != nil {
					go s.Term.Close()
					s.Term = nil
				}
				app.startTerminal(s, s.openedIn)
			})
		})
	}
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case s.Starting:
		ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Spinner()
			widgets.MutedText(tr("Starting terminal…"))
		})
	case s.termErr != "":
		restart(tr("Terminal unavailable"), s.termErr)
	case s.Term == nil:
		restart(tr("Terminal unavailable"), tr("Close and reopen the terminal panel"))
	case terminalExited(s.Term):
		restart(tr("Terminal exited"), fmt.Sprintf(tr("Exit code %d"), s.Term.ExitCode()))
	default:
		ui.Box().Style(style.Grow(1), style.MinHeight(0), style.Background(widgets.Canvas), style.Padding(6, 4, 4, 8)).Children(func() {
			// Keep the terminal distinct from the loading state's children so
			// AutoFocus runs when the asynchronously created terminal appears.
			// TODO(mygo 1.0): panelTerminalView no longer takes a context: give the key to the element it makes with .Key
			panelTerminalView(s, &app.terminalInput)
		})
	}
}

type treeRow struct {
	entry projectfiles.FileEntry
	depth int
}

func (p *panelProject) treeRows() []treeRow {
	var rows []treeRow
	var visit func(rel string, depth int)
	visit = func(rel string, depth int) {
		for _, e := range p.dirs[rel] {
			rows = append(rows, treeRow{entry: e, depth: depth})
			if e.Dir && p.expanded[e.Rel] {
				visit(e.Rel, depth+1)
			}
		}
	}
	visit("", 0)
	return rows
}

func (app *App) loadDir(p *panelProject, rel string) {
	if p.loading[rel] != 0 {
		return
	}
	app.reloadDir(p, rel, app.C.WorkspaceFiles())
}

func (app *App) reloadDir(p *panelProject, rel string, files projectaccess.Files) {
	p.dirLoad++
	load := p.dirLoad
	p.loading[rel] = load
	root := p.Cwd
	uiruntime.GoAsync(func() {
		entries, err := files.ReadDir(root, rel)
		app.C.Dispatch(func() {
			// A refresh after creation supersedes any earlier read.
			if p.loading[rel] != load {
				return
			}
			delete(p.loading, rel)
			if err != nil {
				p.dirErr[rel] = err.Error()
				delete(p.dirs, rel)
				return
			}
			delete(p.dirErr, rel)
			p.dirs[rel] = entries
		})
	})
}

func (app *App) openFile(p *panelProject, rel string) {
	if p.Selected != rel {
		p.closeFilePreviews()
	}
	p.Selected = rel
	// An editor already open keeps its unsaved edits.
	if ed := p.Editors[rel]; ed != nil && ed.err == "" {
		return
	}
	kind := projectfiles.ImageFileKind(rel)
	ed := &fileEditor{loading: true, Preview: strings.EqualFold(path.Ext(rel), ".md") || isHTMLFile(rel) || kind != ""}
	p.Editors[rel] = ed
	root := p.Cwd
	files := app.C.WorkspaceFiles()
	uiruntime.GoAsync(func() {
		var text string
		var img ui.ImageSource
		var err error
		if kind == "bitmap" {
			var data []byte
			data, err = files.ReadImage(root, rel)
			if err == nil {
				if img, err = ui.DecodeImage(data); err != nil {
					err = fmt.Errorf(tr("Unable to decode image: %w"), err)
				}
			}
		} else {
			text, err = files.ReadText(root, rel)
			if err == nil && kind == "svg" {
				img = svgPreview(text)
			}
		}
		app.C.Dispatch(func() {
			ed.loading = false
			if err != nil {
				ed.err = err.Error()
				return
			}
			ed.image = img
			if kind == "bitmap" {
				return
			}
			buf := editor.NewBuffer(text)
			buf.SetLanguage(editor.LanguageFor(rel))
			ed.State = &editor.State{Buffer: buf, Label: rel}
		})
	})
}

func (app *App) saveFile(p *panelProject, rel string, ed *fileEditor) {
	if ed.State == nil || !ed.State.Buffer.Modified() || ed.saving {
		return
	}
	buf := ed.State.Buffer
	if app.C.RemoteHost() {
		text, root, cl := buf.String(), p.Cwd, app.C.State().Remote
		ed.saving, ed.saveErr = true, ""
		uiruntime.GoAsync(func() {
			err := cl.Call("host", svcproto.HostRequest{Action: "write", Project: root, Path: rel, Text: text}, nil)
			app.C.Dispatch(func() {
				ed.saving = false
				if err != nil {
					ed.saveErr = tr("Unable to save: ") + err.Error()
					return
				}
				ed.saveErr = ""
				if buf.String() == text {
					buf.MarkSaved()
				}
				if app.panel != nil && app.panel.find(surfaceDiff) != nil {
					app.refreshDiff(p)
				}
			})
		})
		return
	}
	err := fsutil.WriteFileAtomic(filepath.Join(p.Cwd, rel), func(f *os.File) error {
		_, err := buf.WriteTo(f)
		return err
	})
	if err != nil {
		ed.saveErr = tr("Unable to save: ") + err.Error()
		return
	}
	ed.saveErr = ""
	buf.MarkSaved()
	if app.panel != nil && app.panel.find(surfaceDiff) != nil {
		app.refreshDiff(p)
	}
}

func (app *App) filesView(p *panelProject) {
	if p.Selected != "" {
		// TODO(mygo 1.0): fileEditorView no longer takes a context: give the key to the element it makes with .Key
		app.fileEditorView(p, p.Selected)
		return
	}
	// TODO(mygo 1.0): panelBar no longer takes a context: give the key to the element it makes with .Key
	panelBar(func() {
		ui.Box().Style(style.Grow(1))
		// TODO(mygo 1.0): newFileButton no longer takes a context: give the key to the element it makes with .Key
		p.newFileButton("")
	})
	if p.newFile != nil {
		// TODO(mygo 1.0): newFileView no longer takes a context: give the key to the element it makes with .Key
		app.newFileView(p)
	}
	rows := p.treeRows()
	p.tree.Key = func(i int) any { return rows[i].entry.Rel }
	// Rows below a folder opened or closed glide to their places.
	p.tree.MoveAnimation = &widgets.SpringSmooth
	p.tree.Label = func(i int) string { return rows[i].entry.Name }
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	ui.List(&p.tree, len(rows), func(i int) {
		app.treeRowView(p, rows[i])
	}).Key("tree").
		Style(style.Grow(1), style.MinHeight(0), style.Padding(4, 8)).Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case p.dirErr[""] != "":
			panelMessage(tr("Unable to read workspace"), p.dirErr[""])
		case p.loading[""] != 0 && len(rows) == 0:
			ui.Row().Style(style.Gap(8), style.Margin(style.AutoMargin)).Children(func() {
				ui.Spinner()
				widgets.MutedText(tr("Loading files…"))
			})
		case len(rows) == 0:
			panelMessage(tr("This folder is empty"), p.Cwd)
		}
	})
}

func (app *App) treeRowView(p *panelProject, r treeRow) {
	e := r.entry
	row := widgets.Quiet().FillWidth().Height(26).Gap(6).PaddingX(0).PaddingStart(6 + float32(r.depth)*14).Label(e.Name)
	if e.Dir {
		row.ContextMenu(func(m *ui.Menu) {
			item := m.Item(tr("Create file")).Disabled(p.newFile != nil && p.newFile.busy)
			if item.Chosen() {
				p.startNewFile(e.Rel)
			}
		})
	}
	row.Children(func() {
		if e.Dir {
			widgets.Turn(widgets.Icon("chevron-right", 12, widgets.Muted), p.expanded[e.Rel], 90)
			widgets.Icon("folder", 14, widgets.Faint)
		} else {
			ui.Box().Style(style.Width(12), style.NoShrink(true))
			widgets.Icon("file", 14, widgets.Muted)
		}
		ui.Text(e.Name).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if e.Dir && p.loading[e.Rel] != 0 {
			ui.Spinner().Style(style.FontSize(11))
		}
		if e.Dir && row.Hovered() {
			// TODO(mygo 1.0): newFileButton no longer takes a context: give the key to the element it makes with .Key
			p.newFileButton(e.Rel)
		}
	})
	if !row.Clicked() {
		return
	}
	if !e.Dir {
		app.openFile(p, e.Rel)
		return
	}
	p.expanded[e.Rel] = !p.expanded[e.Rel]
	if p.expanded[e.Rel] {
		app.loadDir(p, e.Rel)
	}
}

func (app *App) fileEditorView(p *panelProject, rel string) {
	c := ui.Current()
	ed := p.Editors[rel]
	if ed == nil {
		p.Selected = ""
		return
	}
	markdownFile := strings.EqualFold(path.Ext(rel), ".md")
	htmlFile := isHTMLFile(rel)
	imageKind := projectfiles.ImageFileKind(rel)
	ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		panelBar(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			if widgets.ToolButton(c.Key("back"), "arrow-left", tr("Back to file list")).Clicked() {
				ed.closeHTMLPreview()
				p.Selected = ""
			}
			ui.Text(rel).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12), style.TextColor(widgets.Muted))
			if (markdownFile || htmlFile || imageKind == "svg") && ed.State != nil {
				label, symbol := tr("Preview"), "eye"
				if ed.Preview {
					label, symbol = tr("Source"), "code"
				}
				if widgets.ToolButton(c.Key("preview"), symbol, label).Clicked() {
					ed.Preview = !ed.Preview
					if !ed.Preview {
						ed.closeHTMLPreview()
					}
					if ed.Preview && imageKind == "svg" {
						ed.image = svgPreview(ed.State.Buffer.String())
					}
				}
			}
			if htmlFile && ed.Preview && ed.State != nil {
				if widgets.ToolButton(c.Key("reload"), "refresh", tr("Reload")).Clicked() {
					ed.closeHTMLPreview()
				}
			}
			if ed.State != nil && ed.State.Buffer.Modified() {
				if widgets.ToolButton(c.Key("save"), "device-floppy", tr("Save (⌘S)")).Disabled(ed.saving).Clicked() {
					app.saveFile(p, rel, ed)
				}
			}
		})
		if p.Selected != rel {
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ed.saveErr != "" {
			ui.Text(ed.saveErr).Style(style.FontSize(11), style.TextColor(widgets.Danger), style.Padding(4, 10))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ed.saving {
			ui.Text(tr("Saving…")).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.Padding(4, 10))
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case ed.loading:
			ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Spinner()
				widgets.MutedText(tr("Loading files…"))
			})
		case ed.err != "":
			panelMessage(tr("Unable to open this file"), ed.err)
		case ed.Preview && imageKind != "" && ed.image == nil:
			panelMessage(tr("Unable to preview this image"), tr("Invalid SVG content or missing dimensions. Switch to source to view it."))
		case ed.Preview && imageKind != "":
			w, h := ui.ImageSize(ed.image)
			ui.Column().Key("image").Style(style.Grow(1), style.MinHeight(0), style.Padding(16), style.Gap(8), style.Background(widgets.Canvas)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
					ui.Image(ed.image).Fit(ui.ScaleDown).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(path.Base(rel))
				})
				ui.Textf("%d × %d", int(w+0.5), int(h+0.5)).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.TextAlign(style.Center), style.Width(style.Fill))
			})
		case ed.Preview && htmlFile && ed.State != nil:
			app.htmlPreviewView(p, rel, ed)
		case ed.Preview && ed.State != nil:
			ui.ScrollView().Key("preview").Style(style.Grow(1), style.MinHeight(0), style.Background(widgets.Canvas)).Children(func() {
				ui.Column().Style(style.Padding(16, 20)).Children(func() {
					markdown.View(ed.State.Buffer.String(), &app.Md)
				})
			})
		default:
			editor.View(c.Key("editor"), ed.State).Grow(1).FillWidth().Background(widgets.Canvas).
				OnShortcut(ui.Cmd, ui.KeyS, func() { app.saveFile(p, rel, ed) })
		}
	})
}

func (app *App) refreshDiff(p *panelProject) {
	if app.C.State().Cwd == p.Cwd {
		app.forceRefreshRepoStatus(p.Cwd)
	}
	p.diffGen++
	gen, root, src := p.diffGen, p.Cwd, p.Changes.Source
	p.Changes.Busy = true
	parent := app.C.State().Ctx
	if parent == nil {
		parent = context.Background()
	}
	files := app.C.WorkspaceFiles()
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		snap, err := files.Diff(ctx, root, src)
		app.C.Dispatch(func() {
			if p.diffGen != gen {
				return
			}
			p.Changes.Busy = false
			if err != nil {
				p.Changes.SetError(err.Error())
				return
			}
			if i := p.Changes.SetSnapshot(snap); i >= 0 {
				app.loadDiffFile(p, i)
			}
		})
	})
}

func (app *App) loadDiffFile(p *panelProject, i int) {
	if !p.Changes.SelectFile(i) {
		return
	}
	f, snap, gen, root := p.Changes.Snapshot.Files[i], *p.Changes.Snapshot, p.diffGen, p.Cwd
	parent := app.C.State().Ctx
	if parent == nil {
		parent = context.Background()
	}
	files := app.C.WorkspaceFiles()
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		old, new, err := files.Sides(ctx, root, snap, f)
		app.C.Dispatch(func() {
			if p.diffGen != gen || p.Changes.Path != f.Path {
				return
			}
			if err != nil {
				p.Changes.SideNote = err.Error()
				return
			}
			p.Changes.SetSides(old, new)
		})
	})
}

func (app *App) gitSurface(p *panelProject, s *PanelSurface) {
	c := ui.Current()
	status := app.currentRepoStatus(p.Cwd, app.C.Current().Busy)
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		widgets.GitHeader(c.Key("repo"), p.Cwd, status, false)
		if !app.C.RemoteHost() {
			widgets.GitTabs(c.Key("tabs"), &s.gitView, false, p.worktrees.busy, func() {
				app.refreshWorktrees(p)
				app.forceRefreshRepoStatus(p.Cwd)
			})
		}
		if s.gitView == 1 && !app.C.RemoteHost() {
			// TODO(mygo 1.0): worktreesView no longer takes a context: give the key to the element it makes with .Key
			app.worktreesView(p)
		} else {
			widgets.GitChanges(c.Key("changes"), &p.Changes, false,
				func() { app.refreshDiff(p) },
				func(i int) { app.loadDiffFile(p, i) })
		}
	})
}

// browserURL turns what is typed in the address bar into a URL: a port is a
// local server, a host without a scheme is https, local hosts http.
func BrowserURL(input string) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return ""
	}
	if _, err := strconv.Atoi(s); err == nil {
		return "http://localhost:" + s
	}
	if strings.Contains(s, "://") || strings.HasPrefix(s, "about:") {
		return s
	}
	for _, local := range []string{"localhost", "127.", "0.0.0.0", "[::1]"} {
		if strings.HasPrefix(s, local) {
			return "http://" + s
		}
	}
	return "https://" + s
}
