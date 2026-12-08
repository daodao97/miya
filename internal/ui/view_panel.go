package desktopui

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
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
	projectgit "miya/internal/project/git"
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
	gitView        *ui.Signal[int]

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
	State     *editor.State
	err       string
	loading   bool
	Preview   bool
	saveErr   string
	saving    bool
	focusText bool
	// image is the picture an image file previews as; an SVG's is parsed
	// again from its text each time the preview opens.
	image ui.ImageSource
	html  *PanelSurface
}

func (ed *fileEditor) modified() bool {
	if ed.State == nil {
		return false
	}
	_ = ed.State.Version()
	return ed.State.Buffer.Modified()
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
	changed  *ui.Signal[uint64]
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

	Changes        widgets.GitChangesState
	diffGen        int
	worktrees      worktreesViewState
	worktreeAction widgets.GitWorktreeActionState
}

func (p *panelProject) version() *ui.Signal[uint64] {
	if p.changed == nil {
		p.changed = ui.NewSignal[uint64](0)
	}
	return p.changed
}

func (p *panelProject) update() {
	if p.changed != nil {
		p.changed.Update(func(v uint64) uint64 { return v + 1 })
	}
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

func (p *panelState) activeSurface() *PanelSurface {
	if p.Active >= 0 && p.Active < len(p.Surfaces) {
		return p.Surfaces[p.Active]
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
	if !p.Visible {
		p.Visible = true
		app.Bump()
	}
}

func (app *App) HidePanel(p *panelState) {
	if p.Visible {
		p.Visible = false
		app.Bump()
	}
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
	defer app.Bump()
	p.Visible = true
	if k.single() {
		for i, s := range p.Surfaces {
			if s.Kind == k {
				p.Active = i
				if k == surfaceDiff {
					s.gitView.Set(0)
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
		s.gitView = ui.NewSignal(0)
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
	app.Bump()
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
		if ed.modified() {
			return true
		}
	}
	return false
}

// rightPanel is the panel beside the conversation, with a divider that
// resizes it.
func (app *App) rightPanel(p *panelState) {
	if app.panelWidth <= 0 {
		app.panelWidth = 460
	}
	// Any turn in the project may have changed its files.
	type projectActivity struct {
		project *panelProject
		busy    bool
	}
	ui.Watch(func() projectActivity {
		app.track()
		project := app.Panel().Project
		return projectActivity{project, app.C.ProjectBusy(project.Cwd)}
	}, func(activity, _ projectActivity) {
		if activity.project.lastBusy && !activity.busy {
			app.workspaceChanged(p)
		}
		activity.project.lastBusy = activity.busy
	})

	// The panel fades in as it opens; its place and width follow the
	// divider at once, so nothing of it lags a drag.
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	divider := ui.Box().Key("panel-divider").Style(style.Width(5), style.Height(style.Fill), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Label(tr("Resize right panel")).Style(widgets.PaneFadeIn)
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	widgets.ResizeDivider(divider, 4, func(dx float32) {
		app.panelWidth = min(max(app.panelWidth-dx, 320), 960)
		app.Bump()
	})
	// TODO(mygo 1.0): .Width(app.panelWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("right-panel").Style(style.Width(func() float32 { app.revSignal().Get(); return app.panelWidth }), style.NoShrink(true), style.Height(style.Fill), style.Background(widgets.Side), style.Overflow(style.Clip)).Style(widgets.PaneFadeIn).Children(func() {
		app.panelHeader(p)
		type surfaceView struct {
			surface *PanelSurface
			project *panelProject
		}
		ui.DynamicOn(func() surfaceView {
			app.track()
			panel := app.Panel()
			s := panel.activeSurface()
			view := surfaceView{surface: s}
			if s != nil && (s.Kind == SurfaceFiles || s.Kind == surfaceDiff) {
				view.project = panel.Project
			}
			return view
		}, func(view surfaceView) {
			s := view.surface
			if s == nil {
				ui.Column().Key("surface:chooser").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), widgets.CrossFade).Children(func() {
					app.panelChooser(p)
				})
				return
			}
			// A browser's system webview appears and disappears at once.
			surface := ui.Column().Key(fmt.Sprint("surface:", s.Id)).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
			if s.Kind != surfaceBrowser {
				surface.Style(widgets.CrossFade)
			}
			surface.Children(func() {
				switch s.Kind {
				case surfaceBrowser:
					app.browserView(s)
				case SurfaceTerminal:
					app.terminalView(s)
				case SurfaceFiles:
					app.filesView(view.project)
				case surfaceDiff:
					app.gitSurface(view.project, s)
				case SurfaceRuntime:
					app.runtimeSurface(p, s)
				}
			})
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
	ui.Row().Style(style.Height(56), style.NoShrink(true), style.Align(style.Center), style.Gap(6), style.Padding(0, 14, 0, 10)).DragWindow().Children(func() {
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0)).Key("tabs").Scrollbars(false).Label(tr("Right panel tabs")).Children(func() {
			ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
				ui.For(func() []*PanelSurface {
					app.revSignal().Get()
					return p.Surfaces
				}, func(s *PanelSurface) int { return s.Id }, func(s *PanelSurface) {
					ui.Box().Style(widgets.RowMotion).Children(func() { app.panelTab(p, s) })
				})
			})
		})
		ui.Show(func() bool {
			app.revSignal().Get()
			return len(p.Surfaces) > 0
		}, func() {
			add := widgets.ToolButton("plus", tr("Add panel tab")).Key("add-surface")
			add.PopoverMenuButton(func(m *ui.Menu) {
				for _, k := range surfaceKinds {
					item := m.Item(k.label())
					if k.single() && p.find(k) != nil {
						item.Checked(true)
					}
					item.OnClick(func() { app.openSurface(p, k) })
				}
			})
		})
		widgets.ToolButton("layout-sidebar-right", tr("Hide right panel")).Key("hide-panel").Tooltip(tr("Hide right panel · ") + ShortcutKeys(ui.Cmd|ui.Alt, "B")).OnClick(func() {
			app.HidePanel(p)
		})
	})
}

func (app *App) panelTab(p *panelState, s *PanelSurface) {
	active := func() bool {
		app.revSignal().Get()
		return p.activeSurface() == s
	}
	type tabLabel struct{ text, icon string }
	info := ui.NewMemo(func() tabLabel {
		app.track()
		if s.Kind == SurfaceFiles {
			app.Panel().Project.version().Get()
		}
		text, icon := app.surfaceLabel(p, s)
		return tabLabel{text, icon}
	})
	label := func() string { return info.Get().text }
	tab := ui.ButtonBase().Style(style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(6), style.Height(28), style.MinWidth(100), style.MaxWidth(176), style.Padding(0, 8, 0, 8), style.Radius(6),
		style.Dynamic(func() style.Attr {
			if active() {
				return style.Background(widgets.Chosen)
			}
			return style.Hover(style.Background(widgets.Hover))
		}), widgets.HoverColors).Label(label)
	if s.Kind == SurfaceTerminal && s.openedIn != "" {
		tab.Label(s.Kind.label() + " · " + s.openedIn).Tooltip(s.openedIn)
	}
	tab.Children(func() {
		ui.DynamicOn(func() string { return info.Get().icon }, func(symbol string) { widgets.Icon(symbol, 13, widgets.Muted) })
		ui.Text(label).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12), style.TextColor(func() style.Color {
			if active() {
				return widgets.Ink
			}
			return widgets.Muted
		}))
		if s.Kind == SurfaceFiles {
			ui.Show(func() bool {
				app.track()
				app.Panel().Project.version().Get()
				return p.Dirty(s)
			}, func() {
				ui.Box().Key("dirty").Style(style.Width(7), style.Height(7), style.Radius(4), style.NoShrink(true), style.Background(style.Hex("#e0a030"))).Tooltip(tr("Unsaved changes. Press ⌘S to save."))
			})
		}
		x := ui.ButtonBase().Key("close").Style(style.Width(16), style.Height(16), style.NoShrink(true), style.Radius(4), style.Justify(style.Center), style.Align(style.Center)).Label(func() string { return tr("Close") + label() })
		x.Style(style.Hover(style.Background(widgets.Chosen)), widgets.HoverColors)
		x.Children(func() { widgets.Icon("x", 10, widgets.Muted) })
		x.OnClick(func() { app.closeSurface(p, slices.Index(p.Surfaces, s)) })
	})
	tab.OnClick(func() {
		if i := slices.Index(p.Surfaces, s); i >= 0 {
			p.Active = i
			app.Bump()
		}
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
	card.Style(style.Hover(style.Background(widgets.Canvas), style.BorderColor(widgets.Border)), style.Pressed(style.Background(widgets.Pressed), style.BorderColor(widgets.Border)))
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	card.Style(widgets.HoverColors)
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
	defer app.Bump()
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
	ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		panelBar(func() {
			if s.web != nil {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				widgets.ToolButton("arrow-left", tr("Back")).Key("back").OnClick(func() {
					defer app.Bump()
					s.web.Page().GoBack()
				})
				widgets.ToolButton("arrow-right", tr("Forward")).Key("forward").OnClick(func() {
					defer app.Bump()
					s.web.Page().GoForward()
				})
				widgets.ToolButton("refresh", tr("Reload")).Key("reload").OnClick(func() {
					defer app.Bump()
					s.web.Page().Reload()
				})
			}
			address := widgets.ValueSignal(&s.address)
			ui.Watch(func() string {
				app.revSignal().Get()
				return s.address
			}, func(v, _ string) { address.Set(v) })
			in := ui.TextInput(address).Placeholder(tr("Enter a URL or localhost port"))
			in.Key("address").Label(tr("Address")).Style(style.Grow(1), style.FontSize(12))
			if !s.suppressFocus && s.loaded == "" {
				in.AutoFocus()
			}
			in.OnSubmit(func() {
				app.navigate(s)
			})
		})
		ui.DynamicOn(func() string {
			app.revSignal().Get()
			return s.webErr
		}, func(err string) {
			if err != "" {
				panelMessage(tr("Browser unavailable"), err)
			} else if s.web != nil {
				ui.WebView(s.web).Style(style.Grow(1))
			}
		})
	})
}

func (app *App) terminalView(s *PanelSurface) {
	restart := func(title, detail string) {
		ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(24)).Children(func() {
			ui.Text(title).Style(style.FontWeight(500))
			if detail != "" {
				ui.Text(detail).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.TextAlign(style.Center))
			}
			ui.Button(tr("Restart")).Key("restart").OnClick(func() {
				defer app.Bump()
				if term := s.Term; term != nil {
					s.Term = nil
					go term.Close()
				}
				app.startTerminal(s, s.openedIn)
			})
		})
	}
	type terminalViewState struct {
		term             *panelTerminal
		err              string
		starting, exited bool
	}
	ui.DynamicOn(func() terminalViewState {
		app.revSignal().Get()
		return terminalViewState{s.Term, s.termErr, s.Starting, s.Term != nil && terminalExited(s.Term)}
	}, func(state terminalViewState) {
		switch {
		case state.starting:
			ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Spinner()
				widgets.MutedText(tr("Starting terminal…"))
			})
		case state.err != "":
			restart(tr("Terminal unavailable"), state.err)
		case state.term == nil:
			restart(tr("Terminal unavailable"), tr("Close and reopen the terminal panel"))
		case state.exited:
			restart(tr("Terminal exited"), fmt.Sprintf(tr("Exit code %d"), state.term.ExitCode()))
		default:
			ui.Box().Style(style.Grow(1), style.MinHeight(0), style.Background(widgets.Canvas), style.Padding(6, 4, 4, 8)).Children(func() {
				panelTerminalView(s, &app.terminalInput, selectTerminalInputSource)
			})
		}
	})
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
			defer p.update()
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
	defer p.update()
	newSelection := p.Selected != rel
	if newSelection {
		p.closeFilePreviews()
	}
	p.Selected = rel
	// An editor already open keeps its unsaved edits.
	if ed := p.Editors[rel]; ed != nil && ed.err == "" {
		ed.focusText = ed.focusText || newSelection
		return
	}
	kind := projectfiles.ImageFileKind(rel)
	ed := &fileEditor{loading: true, focusText: true, Preview: strings.EqualFold(path.Ext(rel), ".md") || isHTMLFile(rel) || kind != ""}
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
			defer p.update()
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
	defer app.Bump()
	buf := ed.State.Buffer
	if app.C.RemoteHost() {
		text, root, cl := buf.String(), p.Cwd, app.C.State().Remote
		ed.saving, ed.saveErr = true, ""
		uiruntime.GoAsync(func() {
			err := cl.Call("host", svcproto.HostRequest{Action: "write", Project: root, Path: rel, Text: text}, nil)
			app.C.Dispatch(func() {
				defer app.Bump()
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
	// Keep the open document mounted as directory refreshes complete.
	type selection struct {
		path    string
		editor  *fileEditor
		loading bool
	}
	ui.DynamicOn(func() selection {
		p.version().Get()
		ed := p.Editors[p.Selected]
		return selection{p.Selected, ed, ed != nil && ed.loading}
	}, func(selected selection) {
		if selected.path != "" {
			app.fileEditorView(p, selected.path)
		} else {
			ui.DynamicOn(p.version().Get, func(uint64) { app.fileListView(p) })
		}
	})
}

func (app *App) fileListView(p *panelProject) {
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
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	list := ui.List(rows, func(row treeRow) string { return row.entry.Rel }, func(row treeRow, _ ui.ListRow) {
		app.treeRowView(p, row)
	}).MoveAnimation(widgets.SpringSmooth).RowLabel(func(row treeRow) string { return row.entry.Name })
	list.Key("tree").Style(style.Grow(1), style.MinHeight(0), style.Padding(4, 8)).Children(func() {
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
	row := widgets.Quiet().Style(style.Width(style.Fill)).Style(style.Height(26)).Style(style.Gap(6)).Style(style.PaddingX(0)).Style(style.PaddingStart(6 + float32(r.depth)*14)).Label(e.Name)
	if e.Dir {
		row.ContextMenu(func(m *ui.Menu) {
			item := m.Item(tr("Create file")).Disabled(p.newFile != nil && p.newFile.busy)
			{
				onActivate := func() {
					p.startNewFile(e.Rel)
				}
				item.OnClick(onActivate)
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
		if e.Dir {
			// TODO(mygo 1.0): newFileButton no longer takes a context: give the key to the element it makes with .Key
			p.newFileButton(e.Rel)
		}
	})
	row.OnClick(func() {
		defer app.Bump()
		if !e.Dir {
			app.openFile(p, e.Rel)
			return
		}
		p.expanded[e.Rel] = !p.expanded[e.Rel]
		if p.expanded[e.Rel] {
			app.loadDir(p, e.Rel)
		}
		app.Bump()
	})
}

func (app *App) fileEditorView(p *panelProject, rel string) {

	ed := p.Editors[rel]
	if ed == nil {
		p.Selected = ""
		p.update()
		return
	}
	markdownFile := strings.EqualFold(path.Ext(rel), ".md")
	htmlFile := isHTMLFile(rel)
	imageKind := projectfiles.ImageFileKind(rel)
	htmlReload := ui.NewSignal[uint64](0)
	preview := func() bool {
		app.revSignal().Get()
		return ed.Preview
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		panelBar(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			widgets.ToolButton("arrow-left", tr("Back to file list")).Key("back").OnClick(func() {
				defer app.Bump()
				ed.closeHTMLPreview()
				p.Selected = ""
				p.update()
			})
			ui.Text(rel).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12), style.TextColor(widgets.Muted))
			if (markdownFile || htmlFile || imageKind == "svg") && ed.State != nil {
				ui.DynamicOn(preview, func(showing bool) {
					label, symbol := tr("Preview"), "eye"
					if showing {
						label, symbol = tr("Source"), "code"
					}
					widgets.ToolButton(symbol, label).Key("preview").OnClick(func() {
						defer app.Bump()
						ed.Preview = !ed.Preview
						ed.focusText = true
						if !ed.Preview {
							ed.closeHTMLPreview()
						}
						if ed.Preview && imageKind == "svg" {
							ed.image = svgPreview(ed.State.Buffer.String())
						}
					})
				})
			}
			if htmlFile && ed.State != nil {
				ui.Show(preview, func() {
					widgets.ToolButton("refresh", tr("Reload")).Key("reload").OnClick(func() {
						ed.closeHTMLPreview()
						htmlReload.Update(func(n uint64) uint64 { return n + 1 })
					})
				})
			}
			ui.Show(func() bool {
				app.revSignal().Get()
				return ed.modified()
			}, func() {
				widgets.ToolButton("device-floppy", tr("Save (⌘S)")).Key("save").Disabled(func() bool {
					app.revSignal().Get()
					return ed.saving
				}).OnClick(func() { app.saveFile(p, rel, ed) })
			})
		})
		ui.Dynamic(func() {
			app.revSignal().Get()
			if ed.saveErr != "" {
				ui.Text(ed.saveErr).Style(style.FontSize(11), style.TextColor(widgets.Danger), style.Padding(4, 10))
			}
			if ed.saving {
				ui.Text(tr("Saving…")).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.Padding(4, 10))
			}
		})
		ui.DynamicOn(preview, func(showing bool) {
			focusText := ed.focusText
			if !ed.loading {
				ed.focusText = false
			}
			switch {
			case ed.loading:
				ui.Row().Style(style.Grow(1), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Spinner()
					widgets.MutedText(tr("Loading files…"))
				})
			case ed.err != "":
				panelMessage(tr("Unable to open this file"), ed.err)
			case showing && imageKind != "" && ed.image == nil:
				panelMessage(tr("Unable to preview this image"), tr("Invalid SVG content or missing dimensions. Switch to source to view it."))
			case showing && imageKind != "":
				w, h := ui.ImageSize(ed.image)
				ui.Column().Key("image").Style(style.Grow(1), style.MinHeight(0), style.Padding(16), style.Gap(8), style.Background(widgets.Canvas)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
						ui.Image(func() ui.ImageSource { return ed.image }).Fit(ui.ScaleDown).Style(style.Width(style.Fill), style.Height(style.Fill)).Label(path.Base(rel))
					})
					ui.Textf("%d × %d", int(w+0.5), int(h+0.5)).Style(style.FontSize(11), style.TextColor(widgets.Muted), style.TextAlign(style.Center), style.Width(style.Fill))
				})
			case showing && htmlFile && ed.State != nil:
				ui.DynamicOn(htmlReload.Get, func(uint64) { app.htmlPreviewView(p, rel, ed) })
			case showing && ed.State != nil:
				ui.ScrollView().Key("preview").Style(style.Grow(1), style.MinHeight(0), style.Background(widgets.Canvas)).Children(func() {
					ui.Column().Style(style.Padding(16, 20)).Children(func() {
						doc := markdown.View(ed.State.Buffer.String(), &app.Md)
						doc.TabStop(false)
						if focusText {
							doc.AutoFocus(ui.FocusOptions{PreventScroll: true})
						}
					})
				})
			default:
				// The editor starts autoscrolling once a selection drag
				// leaves its bounds. Leave room below it inside the window.
				ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(0, 0, 16, 0), style.Background(widgets.Canvas)).Children(func() {
					var source ui.Element
					ed.State.OnInput = func(event editor.InputEvent) bool {
						// macOS sends Cmd+A as a menu command, which updates the
						// selection without scheduling a redraw in MyGo.
						if event.Kind == editor.InputCommand && event.Text == "selectAll" {
							source.Relayout()
						}
						return false
					}
					source = editor.View(ed.State).Key("editor").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).
						OnShortcut(ui.Cmd, ui.KeyS, func() { app.saveFile(p, rel, ed) })
					ui.OnCleanup(func() {
						ed.State.OnInput = nil
						source = ui.Element{}
					})
					if focusText {
						source.AutoFocus(ui.FocusOptions{PreventScroll: true})
					}
				})
			}
		})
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
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.DynamicOn(func() projectgit.RepoStatus {
			app.track()
			return app.currentRepoStatus(p.Cwd, app.C.Current().Busy)
		}, func(status projectgit.RepoStatus) {
			widgets.GitHeader(p.Cwd, status, false)
		})
		local := !app.C.RemoteHost()
		if local {
			widgets.GitTabs(s.gitView, false, func() bool {
				app.revSignal().Get()
				return p.worktrees.busy
			}, func() {
				app.refreshWorktrees(p)
				app.forceRefreshRepoStatus(p.Cwd)
			})
		}
		ui.Show(func() bool { return local && s.gitView.Get() == 1 }, func() {
			app.worktreesView(p)
		}, func() {
			widgets.GitChanges(&p.Changes, false,
				func() { app.refreshDiff(p) },
				func(i int) { app.loadDiffFile(p, i) })
		})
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
