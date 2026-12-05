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

	source         projectgit.DiffSource
	sourceName     string
	Diff           *projectgit.DiffSnapshot
	DiffErr        string
	diffBusy       bool
	diffGen        int
	diffFile       int
	DiffView       *editor.DiffState
	DiffViewPath   string
	sideNote       string
	worktrees      worktreesViewState
	worktreeAction worktreeActionState
}

func newPanelProject(cwd string) *panelProject {
	return &panelProject{
		Cwd:        cwd,
		expanded:   map[string]bool{},
		dirs:       map[string][]projectfiles.FileEntry{},
		dirErr:     map[string]string{},
		loading:    map[string]int{},
		Editors:    map[string]*fileEditor{},
		sourceName: projectgit.DiffSourceNames()[0],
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
func (app *App) rightPanel(c *ui.Context, p *panelState) {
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
	divider := ui.Box(c.Key("panel-divider")).Width(5).FillHeight().Shrink(0).Cursor(ui.CursorResizeEW).Label(tr("Resize right panel")).Transition(widgets.PaneFadeIn)
	if dx, _, ok := divider.Dragged(); ok {
		app.panelWidth = min(max(app.panelWidth-dx, 320), 960)
	}
	divider.Children(func() {
		color := widgets.Line
		if divider.Hovered() || divider.Dragging() {
			color = widgets.Muted
		}
		ui.Box(c).Width(1).FillHeight().Margin(0, 0, 0, 4).Background(color)
	})
	ui.Column(c.Key("right-panel")).Width(app.panelWidth).Shrink(0).FillHeight().Background(widgets.Side).Clip().Transition(widgets.PaneFadeIn).Children(func() {
		app.panelHeader(c, p)
		if p.Active < 0 || p.Active >= len(p.Surfaces) {
			ui.Column(c.Key("surface:chooser")).FillWidth().Grow(1).MinHeight(0).Transition(widgets.CrossFade).Children(func() {
				app.panelChooser(c, p)
			})
			return
		}
		s := p.Surfaces[p.Active]
		// A tab crosses to the next. A browser's page is a view of the
		// system's, drawn over the window, which cannot fade: it shows and
		// goes at once.
		surface := ui.Column(c.Key(fmt.Sprint("surface:", s.Id))).FillWidth().Grow(1).MinHeight(0)
		if s.Kind != surfaceBrowser {
			surface.Transition(widgets.CrossFade)
		}
		surface.Children(func() {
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

func (app *App) panelHeader(c *ui.Context, p *panelState) {
	ui.Row(c).Height(56).Shrink(0).AlignItems(ui.Center).Gap(6).Padding(0, 14, 0, 10).DragWindow().Children(func() {
		ui.ScrollHorizontal(c.Key("tabs")).Grow(1).MinWidth(0).Scrollbars(false).Label(tr("Right panel tabs")).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				for i, s := range p.Surfaces {
					// Tabs opened grow in, those closed collapse, and the
					// rest slide over.
					ui.Box(c.Key(fmt.Sprint("tab:", s.Id))).Transition(widgets.RowMotion).Children(func() {
						app.panelTab(c.Key(s.Id), p, i, s)
					})
				}
			})
		})
		if len(p.Surfaces) > 0 {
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

func (app *App) panelTab(c *ui.Context, p *panelState, i int, s *PanelSurface) {
	active := i == p.Active
	label, symbol := app.surfaceLabel(p, s)
	tab := ui.ButtonBase(c).Row().AlignItems(ui.Center).Gap(6).Height(28).MinWidth(100).MaxWidth(176).PaddingX(8).Radius(6).Label(label)
	if s.Kind == SurfaceTerminal && s.openedIn != "" {
		tab.Label(s.Kind.label() + " · " + s.openedIn).Tooltip(s.openedIn)
	}
	if active {
		tab.Background(widgets.Chosen)
	} else if tab.Hovered() {
		tab.Background(widgets.Hover)
	}
	tab.Transition(widgets.HoverColors)
	tab.Children(func() {
		widgets.Icon(c, symbol, 13, widgets.Muted)
		color := widgets.Muted
		if active {
			color = widgets.Ink
		}
		ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(12).TextColor(color)
		if p.Dirty(s) {
			ui.Box(c.Key("dirty")).Size(7, 7).Radius(4).Shrink(0).Background(ui.Hex("#e0a030")).Tooltip(tr("Unsaved changes. Press ⌘S to save."))
		}
		x := ui.ButtonBase(c.Key("close")).Size(16, 16).Shrink(0).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Label(tr("Close") + label)
		if x.Hovered() {
			x.Background(widgets.Chosen)
		}
		x.Transition(widgets.HoverColors)
		x.Children(func() { widgets.Icon(c, "x", 10, widgets.Muted) })
		x.OnClick(func() { app.closeSurface(p, i) })
	})
	if tab.Clicked() {
		p.Active = i
	}
}

func (app *App) panelChooser(c *ui.Context, p *panelState) {
	ui.Column(c).Grow(1).MinHeight(0).AlignItems(ui.Center).Justify(ui.Center).Padding(20, 20, 32, 20).Children(func() {
		ui.Column(c).FillWidth().MaxWidth(360).Gap(16).Children(func() {
			ui.Column(c).FillWidth().Gap(4).PaddingX(4).Children(func() {
				ui.Text(c, tr("Open a panel")).FontSize(15).FontWeight(600)
				ui.Text(c, tr("Choose what to show in the right panel")).FontSize(12).TextColor(widgets.Muted)
			})
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for _, k := range surfaceKinds {
					app.surfaceCard(c.Key(k), p, k)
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

func (app *App) surfaceCard(c *ui.Context, p *panelState, k surfaceKind) {
	card := ui.ButtonBase(c).Row().FillWidth().AlignItems(ui.Center).Gap(12).Padding(11, 12).Radius(10).
		Border(1, widgets.Line).Background(widgets.Panel).Cursor(ui.CursorPointer).Label(k.label())
	switch {
	case card.Pressed():
		card.Background(widgets.Pressed).BorderColor(widgets.Border)
	case card.Hovered():
		card.Background(widgets.Canvas).BorderColor(widgets.Border)
	}
	card.Transition(widgets.HoverColors)
	card.Children(func() {
		ui.Row(c).Size(34, 34).Shrink(0).Radius(8).Background(widgets.Subtle).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			widgets.Icon(c, k.icon(), 17, widgets.Ink)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, k.label()).FontSize(13).FontWeight(500).SingleLine().Ellipsis("…")
			ui.Text(c, k.description()).FontSize(11).TextColor(widgets.Muted).MaxLines(2)
		})
		if hint := k.shortcutHint(); hint != "" {
			ui.Text(c, hint).FontSize(11).TextColor(widgets.Faint).FontFeatures("tnum").Shrink(0)
		} else {
			widgets.Icon(c, "chevron-right", 14, widgets.Faint)
		}
	})
	if card.Clicked() {
		app.openSurface(p, k)
	}
}

func panelMessage(c *ui.Context, title, detail string) {
	ui.Column(c).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Padding(24).Children(func() {
		ui.Text(c, title).FontWeight(500)
		if detail != "" {
			ui.Text(c, detail).FontSize(12).TextColor(widgets.Muted).TextAlign(ui.Center)
		}
	})
}

func panelBar(c *ui.Context, fn func()) {
	ui.Row(c).Height(38).Shrink(0).Padding(0, 10).Gap(4).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(widgets.Line).Children(fn)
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

func (app *App) browserView(c *ui.Context, s *PanelSurface) {
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		panelBar(c, func() {
			if s.web != nil {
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
			in := ui.TextInput(c.Key("address"), &s.address).Placeholder(tr("Enter a URL or localhost port")).Label(tr("Address")).Grow(1).FontSize(12)
			if !s.suppressFocus && s.loaded == "" {
				in.AutoFocus()
			}
			if in.Submitted() {
				app.navigate(s)
			}
		})
		switch {
		case s.webErr != "":
			panelMessage(c, tr("Browser unavailable"), s.webErr)
		case s.web != nil:
			ui.WebView(c, s.web).Grow(1)
		}
	})
}

func (app *App) terminalView(c *ui.Context, s *PanelSurface) {
	restart := func(title, detail string) {
		ui.Column(c).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(8).Padding(24).Children(func() {
			ui.Text(c, title).FontWeight(500)
			if detail != "" {
				ui.Text(c, detail).FontSize(12).TextColor(widgets.Muted).TextAlign(ui.Center)
			}
			if ui.Button(c.Key("restart"), tr("Restart")).Clicked() {
				if s.Term != nil {
					go s.Term.Close()
					s.Term = nil
				}
				app.startTerminal(s, s.openedIn)
			}
		})
	}
	switch {
	case s.Starting:
		ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Spinner(c)
			widgets.MutedText(c, tr("Starting terminal…"))
		})
	case s.termErr != "":
		restart(tr("Terminal unavailable"), s.termErr)
	case s.Term == nil:
		restart(tr("Terminal unavailable"), tr("Close and reopen the terminal panel"))
	case terminalExited(s.Term):
		restart(tr("Terminal exited"), fmt.Sprintf(tr("Exit code %d"), s.Term.ExitCode()))
	default:
		ui.Box(c).Grow(1).MinHeight(0).Background(widgets.Canvas).Padding(6, 4, 4, 8).Children(func() {
			// Keep the terminal distinct from the loading state's children so
			// AutoFocus runs when the asynchronously created terminal appears.
			panelTerminalView(c.Key("terminal"), s, &app.terminalInput)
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

func (app *App) filesView(c *ui.Context, p *panelProject) {
	if p.Selected != "" {
		app.fileEditorView(c.Key("file:"+p.Selected), p, p.Selected)
		return
	}
	panelBar(c.Key("files-toolbar"), func() {
		ui.Box(c).Grow(1)
		p.newFileButton(c.Key("new-file"), "")
	})
	if p.newFile != nil {
		app.newFileView(c.Key("new-file-form"), p)
	}
	rows := p.treeRows()
	p.tree.Key = func(i int) any { return rows[i].entry.Rel }
	// Rows below a folder opened or closed glide to their places.
	p.tree.MoveAnimation = &widgets.SpringSmooth
	p.tree.Label = func(i int) string { return rows[i].entry.Name }
	ui.List(c.Key("tree"), &p.tree, len(rows), func(i int) {
		app.treeRowView(c, p, rows[i])
	}).Grow(1).MinHeight(0).Padding(4, 8).Children(func() {
		switch {
		case p.dirErr[""] != "":
			panelMessage(c, tr("Unable to read workspace"), p.dirErr[""])
		case p.loading[""] != 0 && len(rows) == 0:
			ui.Row(c).Gap(8).Margin(ui.Auto).Children(func() {
				ui.Spinner(c)
				widgets.MutedText(c, tr("Loading files…"))
			})
		case len(rows) == 0:
			panelMessage(c, tr("This folder is empty"), p.Cwd)
		}
	})
}

func (app *App) treeRowView(c *ui.Context, p *panelProject, r treeRow) {
	e := r.entry
	row := widgets.Quiet(c).FillWidth().Height(26).Gap(6).PaddingX(0).PaddingStart(6 + float32(r.depth)*14).Label(e.Name)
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
			widgets.Turn(widgets.Icon(c, "chevron-right", 12, widgets.Muted), p.expanded[e.Rel], 90)
			widgets.Icon(c, "folder", 14, widgets.Faint)
		} else {
			ui.Box(c).Width(12).Shrink(0)
			widgets.Icon(c, "file", 14, widgets.Muted)
		}
		ui.Text(c, e.Name).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(12)
		if e.Dir && p.loading[e.Rel] != 0 {
			ui.Spinner(c).FontSize(11)
		}
		if e.Dir && row.Hovered() {
			p.newFileButton(c.Key("new-file"), e.Rel)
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

func (app *App) fileEditorView(c *ui.Context, p *panelProject, rel string) {
	ed := p.Editors[rel]
	if ed == nil {
		p.Selected = ""
		return
	}
	markdownFile := strings.EqualFold(path.Ext(rel), ".md")
	htmlFile := isHTMLFile(rel)
	imageKind := projectfiles.ImageFileKind(rel)
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		panelBar(c, func() {
			if widgets.ToolButton(c.Key("back"), "arrow-left", tr("Back to file list")).Clicked() {
				ed.closeHTMLPreview()
				p.Selected = ""
			}
			ui.Text(c, rel).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(12).TextColor(widgets.Muted)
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
		if ed.saveErr != "" {
			ui.Text(c, ed.saveErr).FontSize(11).TextColor(widgets.Danger).Padding(4, 10)
		}
		if ed.saving {
			ui.Text(c, tr("Saving…")).FontSize(11).TextColor(widgets.Muted).Padding(4, 10)
		}
		switch {
		case ed.loading:
			ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Spinner(c)
				widgets.MutedText(c, tr("Loading files…"))
			})
		case ed.err != "":
			panelMessage(c, tr("Unable to open this file"), ed.err)
		case ed.Preview && imageKind != "" && ed.image == nil:
			panelMessage(c, tr("Unable to preview this image"), tr("Invalid SVG content or missing dimensions. Switch to source to view it."))
		case ed.Preview && imageKind != "":
			w, h := ui.ImageSize(ed.image)
			ui.Column(c.Key("image")).Grow(1).MinHeight(0).Padding(16).Gap(8).Background(widgets.Canvas).Children(func() {
				ui.Column(c).Grow(1).MinHeight(0).Children(func() {
					ui.Image(c, ed.image).Fill().Fit(ui.ScaleDown).Label(path.Base(rel))
				})
				ui.Text(c, fmt.Sprintf("%d × %d", int(w+0.5), int(h+0.5))).FontSize(11).TextColor(widgets.Muted).TextAlign(ui.Center).FillWidth()
			})
		case ed.Preview && htmlFile && ed.State != nil:
			app.htmlPreviewView(c, p, rel, ed)
		case ed.Preview && ed.State != nil:
			ui.Scroll(c.Key("preview")).Grow(1).MinHeight(0).Background(widgets.Canvas).Children(func() {
				ui.Column(c).Padding(16, 20).Children(func() {
					markdown.View(c, ed.State.Buffer.String(), &app.Md)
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
	gen, root, src := p.diffGen, p.Cwd, p.source
	previous := p.DiffViewPath
	p.diffBusy = true
	parent := app.C.State().Ctx
	if parent == nil {
		parent = context.Background()
	}
	files := app.C.WorkspaceFiles()
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		var snap projectgit.DiffSnapshot
		var err error
		snap, err = files.Diff(ctx, root, src)
		app.C.Dispatch(func() {
			if p.diffGen != gen {
				return
			}
			p.diffBusy = false
			if err != nil {
				if p.Diff == nil {
					p.DiffErr = err.Error()
				} else {
					p.DiffErr = tr("Refresh failed: ") + err.Error()
				}
				return
			}
			p.DiffErr = ""
			p.Diff = &snap
			p.diffFile = 0
			for i, f := range snap.Files {
				if f.Path == previous {
					p.diffFile = i
				}
			}
			p.DiffView, p.DiffViewPath, p.sideNote = nil, "", ""
			if len(snap.Files) > 0 {
				app.loadDiffFile(p, p.diffFile)
			}
		})
	})
}

func (app *App) loadDiffFile(p *panelProject, i int) {
	if p.Diff == nil || i < 0 || i >= len(p.Diff.Files) {
		return
	}
	p.diffFile = i
	f, snap, gen, root := p.Diff.Files[i], *p.Diff, p.diffGen, p.Cwd
	p.DiffViewPath = f.Path
	p.DiffView = nil
	if f.Binary {
		p.sideNote = tr("Binary file; no diff available")
		return
	}
	p.sideNote = ""
	parent := app.C.State().Ctx
	if parent == nil {
		parent = context.Background()
	}
	files := app.C.WorkspaceFiles()
	uiruntime.GoAsync(func() {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		var old, new string
		var err error
		old, new, err = files.Sides(ctx, root, snap, f)
		app.C.Dispatch(func() {
			if p.diffGen != gen || p.DiffViewPath != f.Path {
				return
			}
			if err != nil {
				p.sideNote = err.Error()
				return
			}
			lang := editor.LanguageFor(f.Path)
			before, after := editor.NewBuffer(old), editor.NewBuffer(new)
			before.SetLanguage(lang)
			after.SetLanguage(lang)
			p.DiffView = &editor.DiffState{Old: before, New: after, Layout: editor.DiffUnified}
		})
	})
}

func (app *App) gitSurface(c *ui.Context, p *panelProject, s *PanelSurface) {
	status := app.currentRepoStatus(p.Cwd, app.C.Current().Busy)
	ui.Column(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		if status.IsRepo {
			panelBar(c, func() {
				ui.Text(c, filepath.Base(p.Cwd)).FontSize(12).FontWeight(600).MinWidth(0).MaxWidthPercent(45).
					SingleLine().Ellipsis("…").Tooltip(p.Cwd)
				ui.Box(c).Width(1).Height(14).Shrink(0).MarginX(3).Background(widgets.Line)
				icon := "git-branch"
				if status.Detached && status.Tag == "" {
					icon = "git-commit"
				}
				widgets.Icon(c, icon, 14, widgets.Muted).Shrink(0)
				ui.Text(c, status.HeadLabel()).FontSize(12).FontWeight(600).MinWidth(0).SingleLine().Ellipsis("…").Tooltip(widgets.GitSummary(status))
				if status.Upstream != "" {
					ui.Text(c, status.Upstream).MinWidth(0).SingleLine().Ellipsis("…").FontSize(11).TextColor(widgets.Muted)
				}
				ui.Spacer(c)
				if status.Ahead > 0 {
					ui.Text(c, fmt.Sprintf("↑%d", status.Ahead)).FontSize(11).TextColor(widgets.Success).Shrink(0)
				}
				if status.Behind > 0 {
					ui.Text(c, fmt.Sprintf("↓%d", status.Behind)).FontSize(11).TextColor(widgets.WarnInk).Shrink(0)
				}
			})
		}
		if !app.C.RemoteHost() {
			panelBar(c, func() {
				ui.Segmented(c.Key("git-view"), &s.gitView, tr("Changes"), tr("Worktrees")).Label(tr("Git"))
				if s.gitView == 1 {
					ui.Spacer(c)
					if widgets.ToolButton(c.Key("refresh-worktrees"), "refresh", tr("Refresh")).Disabled(p.worktrees.busy).Clicked() {
						app.refreshWorktrees(p)
						app.forceRefreshRepoStatus(p.Cwd)
					}
				}
			})
		}
		if s.gitView == 1 && !app.C.RemoteHost() {
			app.worktreesView(c.Key("worktrees"), p)
		} else {
			app.diffSurface(c.Key("changes"), p)
		}
	})
}

func (app *App) diffSurface(c *ui.Context, p *panelProject) {
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		panelBar(c, func() {
			// The source, not its name, is the selection: names change with the
			// interface language.
			names := projectgit.DiffSourceNames()
			p.sourceName = names[p.source]
			if ui.Select(c.Key("source"), &p.sourceName, names).Label(tr("Review source")).FontSize(12).Changed() {
				for i, name := range names {
					if name == p.sourceName {
						p.source = projectgit.DiffSource(i)
					}
				}
				p.Diff, p.DiffView, p.DiffViewPath, p.DiffErr = nil, nil, "", ""
				app.refreshDiff(p)
			}
			ui.Spacer(c)
			if p.Diff != nil {
				ui.Text(c, fmt.Sprintf(tr("%d files"), len(p.Diff.Files))).FontSize(11).TextColor(widgets.Muted)
				ui.Text(c, fmt.Sprintf("+%d", p.Diff.Added)).FontSize(11).TextColor(widgets.Success)
				ui.Text(c, fmt.Sprintf("−%d", p.Diff.Deleted)).FontSize(11).TextColor(widgets.Danger)
			}
			if p.diffBusy {
				ui.Spinner(c).FontSize(12)
			}
			if widgets.ToolButton(c.Key("refresh"), "refresh", tr("Refresh")).Clicked() {
				app.refreshDiff(p)
			}
		})
		if p.DiffErr != "" && p.Diff != nil {
			ui.Text(c, p.DiffErr).FontSize(11).TextColor(widgets.Danger).Padding(4, 10)
		}
		switch {
		case p.Diff == nil && p.DiffErr != "":
			panelMessage(c, tr("Unable to read changes"), p.DiffErr)
			return
		case p.Diff == nil:
			ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Spinner(c)
				widgets.MutedText(c, tr("Loading changes…"))
			})
			return
		case len(p.Diff.Files) == 0:
			panelMessage(c, tr("No changes"), projectgit.DiffSourceNames()[p.Diff.Source]+tr(" is empty"))
			return
		}
		ui.Scroll(c.Key("changed-files")).MaxHeight(180).Shrink(0).Children(func() {
			ui.Column(c).Padding(4, 8).Gap(1).Children(func() {
				for i, f := range p.Diff.Files {
					app.changedFileRow(c.Key(f.Path), p, i, f)
				}
			})
		})
		ui.Box(c).Height(1).Shrink(0).Background(widgets.Line)
		switch {
		case p.sideNote != "":
			panelMessage(c, path.Base(p.DiffViewPath), p.sideNote)
		case p.DiffView != nil:
			editor.DiffView(c.Key("diff:"+p.DiffViewPath), p.DiffView).Grow(1).FillWidth().Background(widgets.Canvas)
		default:
			ui.Row(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() { ui.Spinner(c) })
		}
	})
}

func (app *App) changedFileRow(c *ui.Context, p *panelProject, i int, f projectgit.ChangedFile) {
	row := widgets.Quiet(c).FillWidth().Height(26).Gap(6).PaddingX(6).Label(f.Path)
	if i == p.diffFile {
		row.Background(widgets.Chosen)
	}
	row.Children(func() {
		widgets.Icon(c, "file", 13, widgets.Muted)
		dir, name := path.Split(f.Path)
		ui.Text(c, name).MinWidth(0).MaxWidthPercent(60).SingleLine().Ellipsis("…").FontSize(12)
		ui.Text(c, strings.TrimSuffix(dir, "/")).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(11).TextColor(widgets.Muted)
		switch {
		case f.Binary:
			ui.Text(c, tr("Binary")).FontSize(11).TextColor(widgets.Muted)
		default:
			if f.Untracked {
				ui.Text(c, tr("New file")).FontSize(11).TextColor(widgets.Muted)
			}
			ui.Text(c, fmt.Sprintf("+%d", f.Added)).FontSize(11).TextColor(widgets.Success)
			ui.Text(c, fmt.Sprintf("−%d", f.Deleted)).FontSize(11).TextColor(widgets.Danger)
		}
	})
	if row.Clicked() && i != p.diffFile {
		app.loadDiffFile(p, i)
	}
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
