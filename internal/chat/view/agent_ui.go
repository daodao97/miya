package view

import (
	"fmt"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agentui"
	"miya/internal/agentui/sandbox"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/widgets"
	"miya/locales"
)

// PageCall is captured on the UI thread and used off it. Capturing the
// connection prevents an old page from writing to a newly paired computer.
type PageCall func(agentui.Request) (agentui.Reply, error)

type AgentPages struct {
	List       func() []agentui.Meta
	Window     func() *mygo.Window
	Call       func() PageCall
	Connection func() any // comparable connection identity, changed on reconnect
	Dark       func() bool
	selection  *ui.Signal[pageChoice]
	inline     map[string]*ui.Signal[inlineChoice]
	sessions   map[pageMount]*pageSession
}

type pageChoice struct {
	ID, Mode, Latest string
	Reopening        uint64 // version explicitly opened from a collapsed message
}

// The list recycles rows. Keep each disclosure in this window, independently
// of the single page selected for the panel or fullscreen.
type inlineChoice struct {
	Collapsed bool
	Reopening uint64
}

func (p *AgentPages) fold(id string) *ui.Signal[inlineChoice] {
	if p.inline == nil {
		p.inline = make(map[string]*ui.Signal[inlineChoice])
	}
	if p.inline[id] == nil {
		p.inline[id] = ui.NewSignal(inlineChoice{})
	}
	return p.inline[id]
}

func (p *AgentPages) inlineMounted(m agentui.Meta) bool {
	if p.current().ID == m.ID {
		return false
	}
	return m.Status == agentui.Open || m.Version != 0 && p.fold(m.ID).Get().Reopening == m.Version
}

func (p *AgentPages) inlineExpanded(m agentui.Meta) bool {
	return p.inlineMounted(m) && !p.fold(m.ID).Get().Collapsed
}

func (p *AgentPages) toggleInline(m agentui.Meta) bool {
	state := inlineChoice{Collapsed: p.inlineExpanded(m)}
	if m.Status != agentui.Open {
		// Keep an in-flight reopen attached through quick folds too. A
		// successful request publishes a new version, disarming this one.
		state.Reopening = m.Version
	}
	p.fold(m.ID).Set(state)
	if p.current().ID == m.ID {
		p.selectPage("", "")
	} else if p.choice().Peek().ID == m.ID {
		// The last interaction may have finished in the panel. Forget
		// its selection before the service publishes the reopened page.
		p.choice().Set(pageChoice{})
	}
	return !state.Collapsed
}

func (p *AgentPages) choice() *ui.Signal[pageChoice] {
	if p.selection == nil {
		p.selection = ui.NewSignal(pageChoice{})
	}
	return p.selection
}

func (p *AgentPages) latest() pageChoice {
	var choice pageChoice
	for _, m := range p.List() {
		if m.Status == agentui.Open && (m.Display == "panel" || m.Display == "fullscreen") {
			choice = pageChoice{ID: m.ID, Mode: m.Display, Latest: m.ID + ":" + m.Display}
		}
	}
	return choice
}

func (p *AgentPages) selectPage(id, mode string) {
	choice := pageChoice{ID: id, Mode: mode, Latest: p.latest().Latest}
	for _, m := range p.List() {
		if m.ID == id && m.Status != agentui.Open {
			choice.Reopening = m.Version
			break
		}
	}
	p.choice().Set(choice)
}

// OpenPinned runs only after navigation has selected the owner.
func (app *View) OpenPinned(id string) {
	if app == nil || app.Pages == nil {
		return
	}
	for _, m := range app.Pages.List() {
		if m.ID == id && m.PinnedProject != "" {
			mode := "panel"
			if app.Mobile {
				mode = "fullscreen"
			}
			app.Pages.selectPage(id, mode)
			return
		}
	}
}

func (p *AgentPages) current() pageChoice {
	latest := p.latest()
	selected := p.choice().Get()
	if selected.Latest != latest.Latest {
		return latest
	}
	if selected.ID == "" {
		return pageChoice{}
	}
	for _, m := range p.List() {
		if m.ID == selected.ID && (m.Status == agentui.Open || selected.Reopening != 0 && selected.Reopening == m.Version) {
			return selected
		}
	}
	return latest
}

func (app *View) pageHeaderHeight() float32 {
	if app.Mobile {
		return 48
	}
	return 36
}

func (app *View) generatedRows(get func() msgfmt.ActivityRun, rows *ListHandle) {
	p := app.Pages
	if p == nil {
		return
	}
	ui.ForStore(func() []agentui.Meta {
		run := get()
		if !run.Activity {
			return nil
		}
		var rows []agentui.Meta
		for _, m := range p.List() {
			for _, msg := range run.Messages {
				if m.Item != "" && m.Item == msg.ItemID || m.Item == "" && m.Message == msg.ID {
					rows = append(rows, m)
					break
				}
			}
		}
		return rows
	}, func(m agentui.Meta) string { return m.ID }, func(row *ui.Store[agentui.Meta]) {
		card := ui.Column().Key("generated:"+ui.Untrack(row.Get).ID).Style(s.Width(s.Fill), s.Margin(4, 0), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(10), s.Padding(0, 8, 4, 8))
		reveal := false
		ui.Watch(card.Size().Get, func(size, prev ui.Size) {
			// Once laid out, show the start of a page opened near the bottom.
			// Later resizes from the document must not scroll the conversation.
			if reveal && size.Height > prev.Height {
				reveal = false
				card.Reveal(ui.Rect{H: min(size.Height, 144)})
			}
		})
		card.Children(func() {
			app.pageHeader(row.Get, "inline", func() {
				holdList(app.Lists[app.shownThread])
				reveal = p.toggleInline(row.Get())
			})
			window := ui.Current().Size()
			viewport := func() float32 { return window.Get().Height }
			if rows != nil && rows.viewportHeight != nil {
				viewport = rows.viewportHeight
			}
			app.pageBody(row.Get, func() float32 {
				// Reserve the header, card margins, border and bottom padding.
				return viewport() - app.pageHeaderHeight() - 14
			})
		})
	})
}

func (app *View) AgentPanelVisible() bool {
	return app != nil && app.Pages != nil && !app.Mobile && app.Pages.current().Mode == "panel"
}

// DismissAgentPage only changes this window's layout. The close request
// that ends a pending tool call is a separate action.
func (app *View) DismissAgentPage() bool {
	if app == nil || app.Pages == nil || app.Pages.current().ID == "" {
		return false
	}
	app.Pages.selectPage("", "")
	return true
}

// AgentPanel occupies the same resizable pane as the desktop workspace tabs.
func (app *View) AgentPanel() {
	app.agentSurface(true)
}

// AgentOverlay is mounted for the lifetime of the conversation host. On
// phones both expanded modes fill the conversation body inside its safe area.
func (app *View) AgentOverlay() {
	if app.Pages == nil {
		return
	}
	ui.OnCleanup(app.Pages.releaseSessions)
	app.agentSurface(false)
}

func (app *View) agentSurface(panel bool) {
	p := app.Pages
	ui.DynamicOn(p.current, func(choice pageChoice) {
		if choice.ID == "" || panel != (choice.Mode == "panel" && !app.Mobile) {
			return
		}
		get := func() agentui.Meta {
			for _, m := range p.List() {
				if m.ID == choice.ID {
					return m
				}
			}
			return agentui.Meta{}
		}
		surface := ui.Column().Key("generated-overlay:" + choice.ID)
		if panel {
			surface.Style(s.Width(s.Fill), s.Height(s.Fill))
		} else {
			surface.Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0))
			// Keep the workspace underneath from accepting presses while
			// the web view loads or shows a retry message.
			surface.OnClick(func() {})
		}
		surface.Style(s.Background(widgets.Canvas), s.MinHeight(0), s.Padding(0, 10, 8, 10)).Children(func() {
			ui.Shortcut(0, ui.KeyEscape, func() { app.DismissAgentPage() })
			app.pageHeader(get, choice.Mode, nil)
			app.pageBody(get, nil)
		})
	})
}

func (app *View) pageHeader(get func() agentui.Meta, mode string, toggle func()) {
	p := app.Pages
	ctx := ui.Current()
	header := ui.Row().Style(s.Width(s.Fill), s.Height(app.pageHeaderHeight()), s.Align(s.Center), s.Gap(5), s.NoShrink(true))
	if !app.Mobile && mode != "inline" {
		bar := ctx.TitleBar()
		header.DragWindow().Style(s.Dynamic(func() s.Attr {
			b := bar.Get()
			left := float32(0)
			if mode == "fullscreen" {
				left = b.Left
			}
			return s.Of(s.Height(max(44, b.Height)), s.Padding(0, b.Right, 0, left))
		}))
	}
	notice := ui.NewSignal("")
	back := func() { app.DismissAgentPage() }
	title := func() string {
		if title := get().Title; title != "" {
			return title
		}
		return tr("Preview")
	}
	titleText := func() {
		ui.Text(title).Style(s.FontSize(14), s.FontWeight(500), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
	}
	header.Children(func() {
		if mode == "inline" {
			expanded := func() bool { return p.inlineExpanded(get()) }
			disclosure := widgets.Quiet().Style(widgets.HoverColors, s.Grow(1), s.MinWidth(0), s.Padding(0, 2), s.Gap(5)).
				Role(ui.RoleDisclosure).Expanded(expanded).Label(title)
			disclosure.Tooltip(func() string {
				if expanded() {
					return tr("Collapse")
				}
				return tr("Expand")
			})
			if app.Mobile {
				disclosure.Style(s.Height(44))
			}
			disclosure.Children(func() {
				widgets.Icon("code", 16, widgets.Muted)
				titleText()
				app.Chevron(expanded)
			}).OnClick(toggle)
		} else {
			if mode == "fullscreen" && !app.Mobile {
				widgets.Quiet().Label(tr("Back to chat")).Style(s.NoShrink(true)).Children(func() {
					widgets.Icon("arrow-left", 16, widgets.Ink)
					ui.Text(tr("Back to chat"))
				}).OnClick(back)
			} else {
				widgets.Icon("code", 16, widgets.Muted)
			}
			titleText()
		}
		button := func(icon, label string) ui.Element {
			b := widgets.ToolButton(icon, label).Style(s.NoShrink(true))
			if app.Mobile {
				b.Style(s.Width(44), s.Height(44))
			}
			return b
		}
		button("dots", tr("More")).PopoverMenuButton(func(menu *ui.Menu) {
			m := get()
			action := func(op string) func() {
				return func() {
					q, call := m.Request(op), p.Call()
					notice.Set("")
					go func() {
						if _, err := call(q); err != nil {
							ctx.Post(func() { notice.Set(err.Error()) })
						}
					}()
				}
			}
			if m.PinnedProject == "" {
				menu.Item(tr("Pin to project")).OnClick(action("pin"))
			} else {
				menu.Item(tr("Unpin from project")).OnClick(action("unpin"))
			}
			if mode == "inline" && m.Status == agentui.Open {
				menu.Item(tr("Close page")).OnClick(action("close"))
			}
		})
		ui.DynamicOn(func() string { return get().Status }, func(status string) {
			if status == agentui.Submitted && mode == "inline" {
				ui.Text(tr("Done")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
			}
			if mode != "inline" {
				switch {
				case app.Mobile:
					button("chevron-down", tr("Collapse")).OnClick(back)
				case mode == "panel":
					button("arrow-up-right", tr("Expand")).OnClick(func() { p.selectPage(get().ID, "fullscreen") })
					button("x", tr("Collapse")).OnClick(back)
				default:
					button("layout-sidebar-right", tr("Show right panel")).OnClick(func() { p.selectPage(get().ID, "panel") })
				}
				return
			}
			ui.Show(func() bool { return p.current().ID == get().ID }, func() {
				ui.Show(app.AgentPanelVisible, func() {
					button("chevron-left", tr("Back to chat")).OnClick(back)
				})
			}, func() {
				button("arrow-up-right", tr("Open")).OnClick(func() {
					dest := "panel"
					if app.Mobile {
						dest = "fullscreen"
					}
					p.selectPage(get().ID, dest)
				})
			})

		})
	})
	ui.Show(func() bool { return notice.Get() != "" }, func() { ui.Text(notice.Get).Style(s.TextColor(widgets.Danger), s.FontSize(12)) })
}

// A sandbox belongs to one document version, not the slot displaying it.
// In particular, navigating between the row, panel and fullscreen must not
// reload scripts, lose form input or send a second ready event.
type pageMount struct {
	ID           string
	Version      uint64
	Dark, Reopen bool
	Connection   any
	Window       *mygo.Window
}

type pageSession struct {
	users    int
	height   *ui.Signal[float32]
	message  *ui.Signal[string]
	web      *ui.Signal[*pageWebView]
	server   *sandbox.Server
	revision *uint64 // latest requested revision, including an in-flight initial read
}

func (p *AgentPages) attach(key pageMount) *pageSession {
	if p.sessions == nil {
		p.sessions = make(map[pageMount]*pageSession)
	}
	page := p.sessions[key]
	if page == nil {
		page = &pageSession{
			height:  ui.NewSignal(float32(260)),
			message: ui.NewSignal(""),
			web:     ui.NewSignal[*pageWebView](nil),
		}
		p.sessions[key] = page
	}
	page.users++
	ctx := ui.Current()
	ui.OnCleanup(func() {
		page.users--
		if page.users == 0 {
			// Either slot can unmount first. Let the new slot claim this
			// page within the same UI update before freeing its resources.
			ctx.Post(func() {
				if page.users == 0 && p.sessions[key] == page {
					delete(p.sessions, key)
					page.reset()
				}
			})
		}
	})
	return page
}

func (p *AgentPages) releaseSessions() {
	// A closing window may never run a posted cleanup.
	for key, page := range p.sessions {
		delete(p.sessions, key)
		page.reset()
	}
}

func (page *pageSession) reset() {
	page.revision = nil
	if web := page.web.Peek(); web != nil {
		page.web.Set(nil)
		web.Destroy()
	}
	if page.server != nil {
		page.server.Close()
		page.server = nil
	}
}

func (app *View) pageBody(get func() agentui.Meta, inlineLimit func() float32) {
	p := app.Pages
	ui.DynamicOn(func() pageMount {
		m := get()
		reopen := m.Status != agentui.Open
		if inlineLimit != nil {
			if !p.inlineMounted(m) {
				return pageMount{}
			}
		} else if reopen {
			// Closing or submitting also invalidates a mounted slot. Only
			// the explicit Open choice may start another interaction.
			choice := p.current()
			if choice.ID != m.ID || choice.Reopening != m.Version {
				return pageMount{}
			}
		}
		return pageMount{m.ID, m.Version, p.Dark(), reopen, p.Connection(), p.Window()}
	}, func(key pageMount) {
		if key.ID == "" {
			return
		}
		ctx := ui.Current()
		page := p.attach(key)
		call := p.Call()
		load := func(rev uint64) {
			page.load(ctx, key, call, pageOptions(key.Dark, app.Theme), rev)
		}
		ui.Watch(func() uint64 { return get().Revision }, func(rev, _ uint64) { load(rev) })
		body := ui.Column().Key("generated-body:"+key.ID).Style(s.Width(s.Fill), s.MinHeight(0))
		if inlineLimit != nil {
			// Hide the native view without rebuilding the document on expand.
			fold := p.fold(key.ID)
			body.Style(s.Height(func() float32 {
				return max(80, min(page.height.Get(), inlineLimit()))
			})).Hidden(func() bool { return fold.Get().Collapsed })
		} else {
			body.Style(s.Grow(1))
		}
		body.Children(func() {
			ui.DynamicOn(page.message.Get, func(msg string) {
				if msg != "" {
					ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
						ui.Text(msg).Style(s.TextColor(widgets.Muted), s.FontSize(13), s.MaxLines(3))
						widgets.Quiet().Label(tr("Retry")).Children(func() { ui.Text(tr("Retry")).Style(s.TextColor(widgets.Accent)) }).OnClick(func() {
							page.reset()
							page.message.Set("")
							load(get().Revision)
						})
					})
					return
				}
				ui.DynamicOn(page.web.Get, func(web *pageWebView) {
					if web == nil {
						ui.Text(tr("Loading…")).Style(s.TextColor(widgets.Muted), s.FontSize(13), s.AlignSelf(s.Center), s.Margin(16, 0))
						return
					}
					ui.WebView(web).Key("generated-web:"+key.ID).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
				})
			})
		})
	})
}

func (page *pageSession) load(ctx *ui.Context, key pageMount, call PageCall, opts sandbox.Options, rev uint64) {
	if page.revision != nil && *page.revision == rev {
		return
	}
	if key.Window == nil {
		page.message.Set(tr("The browser requires an app window"))
		return
	}
	page.revision = &rev
	action := "read"
	if key.Reopen {
		action = "reopen"
	} else if page.server != nil {
		action = "data"
	}
	go func() {
		reply, err := call(agentui.Request{ID: key.ID, Version: key.Version, Action: action})
		ctx.Post(func() {
			if page.users == 0 || page.revision != &rev {
				return
			}
			switch {
			case err != nil:
				page.message.Set(err.Error())
			case key.Reopen:
				// The service publishes a fresh version. Only mount that
				// version so callbacks cannot target the previous round.
				return
			case reply.Document == nil:
				page.message.Set(tr("Browser unavailable"))
			case page.server != nil:
				page.server.Push(reply.Revision, reply.Document.Data)
			default:
				if err := page.start(ctx, key, call, opts, reply); err != nil {
					page.message.Set(err.Error())
				}
			}
		})
	}()
}

func (page *pageSession) start(ctx *ui.Context, key pageMount, call PageCall, opts sandbox.Options, reply agentui.Reply) error {
	var srv *sandbox.Server
	fail := func(err error) {
		ctx.Post(func() {
			if page.server == srv {
				page.message.Set(err.Error())
			}
		})
	}
	opts.Revision = reply.Revision
	opts.Resize = func(h int) {
		ctx.Post(func() {
			if page.server == srv {
				page.height.Set(float32(h))
			}
		})
	}
	opts.Event = func(q agentui.Request) error {
		q.ID, q.Version = key.ID, key.Version
		_, err := call(q)
		if err != nil {
			fail(err)
		}
		return err
	}
	var err error
	srv, err = sandbox.Start(*reply.Document, opts)
	if err != nil {
		return err
	}
	web, err := newPageWebView(key.Window, srv, opts.Background, fail)
	if err != nil {
		srv.Close()
		return err
	}
	page.server = srv
	page.web.Set(web)
	return nil
}

func pageOptions(dark bool, active *ui.Theme) sandbox.Options {
	palette, theme := widgets.DesktopLight, "light"
	if dark {
		palette, theme = widgets.DesktopDark, "dark"
	}
	hex := func(c s.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	bg, fg := palette.Canvas, palette.Ink
	if active != nil {
		bg, fg = active.Background, active.Text
	}
	return sandbox.Options{Theme: theme, Locale: locales.Current(), Background: hex(bg), Foreground: hex(fg), Accent: hex(palette.AccentColor())}
}
