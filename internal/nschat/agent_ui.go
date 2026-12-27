package nschat

import (
	"fmt"
	"net/url"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/agentui"
	"miya/internal/agentui/sandbox"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/nswidgets"
	"miya/locales"
)

// PageCall invokes an agentUI RPC on the owning backend off the UI thread.
type PageCall func(agentui.Request) (agentui.Reply, error)

// AgentPages coordinates interactive agent-generated UI pages (show_ui /
// update_ui / close_ui) across inline message cards, desktop right panel,
// and fullscreen overlays.
type AgentPages struct {
	List       func() []agentui.Meta
	Call       func() PageCall
	Connection func() any
	Dark       func() bool

	cx        *core.Scope
	selection *core.Signal[pageChoice]
	inline    map[string]*core.Signal[inlineChoice]
	sessions  map[pageMount]*pageSession
}

type pageChoice struct {
	ID, Mode, Latest string
	Reopening        uint64
}

type inlineChoice struct {
	Collapsed bool
	Reopening uint64
}

type pageMount struct {
	ID           string
	Version      uint64
	Dark, Reopen bool
	Connection   any
}

type pageSession struct {
	users    int
	height   *core.Signal[core.Points]
	message  *core.Signal[string]
	url      *core.Signal[string]
	host     string
	server   *sandbox.Server
	revision *uint64
}

func (p *AgentPages) ensureScope(cx *core.Scope) {
	if p.cx == nil {
		p.cx = cx
	}
	if p.selection == nil {
		p.selection = core.NewSignal(p.cx, pageChoice{})
	}
	if p.inline == nil {
		p.inline = make(map[string]*core.Signal[inlineChoice])
	}
	if p.sessions == nil {
		p.sessions = make(map[pageMount]*pageSession)
	}
}

func (p *AgentPages) fold(id string) *core.Signal[inlineChoice] {
	if p.inline == nil {
		p.inline = make(map[string]*core.Signal[inlineChoice])
	}
	if p.inline[id] == nil {
		p.inline[id] = core.NewSignal(p.cx, inlineChoice{})
	}
	return p.inline[id]
}

func (p *AgentPages) latest() pageChoice {
	if p == nil || p.List == nil {
		return pageChoice{}
	}
	var choice pageChoice
	for _, m := range p.List() {
		if m.Status == agentui.Open && (m.Display == "panel" || m.Display == "fullscreen") {
			choice = pageChoice{ID: m.ID, Mode: m.Display, Latest: m.ID + ":" + m.Display}
		}
	}
	return choice
}

func (p *AgentPages) current() pageChoice {
	if p == nil || p.selection == nil {
		return pageChoice{}
	}
	latest := p.latest()
	selected := p.selection.Get()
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

func (p *AgentPages) selectPage(id, mode string) {
	if p == nil || p.selection == nil {
		return
	}
	choice := pageChoice{ID: id, Mode: mode, Latest: p.latest().Latest}
	for _, m := range p.List() {
		if m.ID == id && m.Status != agentui.Open {
			choice.Reopening = m.Version
			break
		}
	}
	p.selection.Set(choice)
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

func (p *AgentPages) toggleInline(m agentui.Meta) {
	state := inlineChoice{Collapsed: p.inlineExpanded(m)}
	if m.Status != agentui.Open {
		state.Reopening = m.Version
	}
	p.fold(m.ID).Set(state)
	if p.current().ID == m.ID {
		p.selectPage("", "")
	} else if p.selection != nil && p.selection.GetUntracked().ID == m.ID {
		p.selection.Set(pageChoice{})
	}
}

// Dismiss closes the expanded panel/fullscreen view for this window without
// closing the underlying agent page tool call.
func (p *AgentPages) Dismiss() bool {
	if p == nil || p.selection == nil || p.current().ID == "" {
		return false
	}
	p.selectPage("", "")
	return true
}

// PanelVisible reports whether an agent page is currently expanded in panel mode.
func (p *AgentPages) PanelVisible(desktop bool) bool {
	return p != nil && desktop && p.current().Mode == "panel"
}

// Release closes all active sandbox servers.
func (p *AgentPages) Release() {
	if p == nil {
		return
	}
	for key, sess := range p.sessions {
		delete(p.sessions, key)
		sess.reset()
	}
}

func (p *AgentPages) attach(cx *core.Scope, key pageMount) *pageSession {
	if p.sessions == nil {
		p.sessions = make(map[pageMount]*pageSession)
	}
	sess := p.sessions[key]
	if sess == nil {
		sess = &pageSession{
			height:  core.NewSignal(p.cx, core.Points(260)),
			message: core.NewSignal(p.cx, ""),
			url:     core.NewSignal(p.cx, ""),
		}
		p.sessions[key] = sess
	}
	sess.users++
	cx.Cleanup(func() {
		sess.users--
		if sess.users == 0 {
			p.cx.Post(func() {
				if sess.users == 0 && p.sessions[key] == sess {
					delete(p.sessions, key)
					sess.reset()
				}
			})
		}
	})
	return sess
}

func (s *pageSession) reset() {
	s.revision = nil
	s.url.Set("")
	s.host = ""
	if s.server != nil {
		s.server.Close()
		s.server = nil
	}
}

func (s *pageSession) load(cx *core.Scope, key pageMount, call PageCall, opts sandbox.Options, rev uint64) {
	if s.revision != nil && *s.revision == rev {
		return
	}
	if call == nil {
		s.message.Set(tr("Browser unavailable"))
		return
	}
	s.revision = &rev
	action := "read"
	if key.Reopen {
		action = "reopen"
	} else if s.server != nil {
		action = "data"
	}
	go func() {
		reply, err := call(agentui.Request{ID: key.ID, Version: key.Version, Action: action})
		cx.Post(func() {
			if s.users == 0 || s.revision != &rev {
				return
			}
			switch {
			case err != nil:
				s.message.Set(err.Error())
			case key.Reopen:
				return
			case reply.Document == nil:
				s.message.Set(tr("Browser unavailable"))
			case s.server != nil:
				s.server.Push(reply.Revision, reply.Document.Data)
			default:
				if err := s.start(cx, key, call, opts, reply); err != nil {
					s.message.Set(err.Error())
				}
			}
		})
	}()
}

func (s *pageSession) start(cx *core.Scope, key pageMount, call PageCall, opts sandbox.Options, reply agentui.Reply) error {
	var srv *sandbox.Server
	fail := func(err error) {
		cx.Post(func() {
			if s.server == srv {
				s.message.Set(err.Error())
			}
		})
	}
	opts.Revision = reply.Revision
	opts.Resize = func(h int) {
		cx.Post(func() {
			if s.server == srv {
				s.height.Set(core.Points(h))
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
	if u, parseErr := url.Parse(srv.URL); parseErr == nil {
		s.host = u.Host
	}
	s.server = srv
	s.url.Set(srv.URL)
	return nil
}

type agentPageAccess struct {
	host string
}

func (a agentPageAccess) WebHosts() []string   { return []string{"127.0.0.1"} }
func (a agentPageAccess) WebSchemes() []string { return nil }
func (a agentPageAccess) Allows(req core.AccessRequest) bool {
	if req.Permission != core.AccessWebView || req.Method != "" {
		return false
	}
	u, err := url.Parse(req.Resource)
	return err == nil && u.Scheme == "http" && u.Host == a.host && u.User == nil
}

func pageSandboxOptions(cx *core.Scope, dark bool) sandbox.Options {
	colors := nswidgets.ColorsOf(cx)
	hex := func(c core.Color) string {
		return fmt.Sprintf("#%02x%02x%02x", (c>>24)&0xff, (c>>16)&0xff, (c>>8)&0xff)
	}
	theme := "light"
	if dark {
		theme = "dark"
	}
	return sandbox.Options{
		Theme:      theme,
		Locale:     locales.Current(),
		Background: hex(colors.Canvas()),
		Foreground: hex(colors.Ink()),
		Accent:     hex(colors.Link()),
	}
}

func (v View) agentPageRows(cx *core.Scope, run func() msgfmt.ActivityRun) core.Node {
	p := v.Pages
	if p == nil || p.List == nil {
		return core.Group(nil)
	}
	p.ensureScope(cx)
	matching := func() []agentui.Meta {
		r := run()
		if !r.Activity {
			return nil
		}
		var rows []agentui.Meta
		for _, m := range p.List() {
			for _, msg := range r.Messages {
				if m.Item != "" && m.Item == msg.ItemID || m.Item == "" && m.Message == msg.ID {
					rows = append(rows, m)
					break
				}
			}
		}
		return rows
	}
	return core.Each(matching, func(m agentui.Meta) string { return m.ID }, func(cx *core.Scope, get func() agentui.Meta, _ func() int) core.Node {
		colors := nswidgets.ColorsOf(cx)
		id := core.Untracked(cx, func() string { return get().ID })
		return core.View{
			TestID: "agent-page-" + id,
			StyleFunc: func() core.Style {
				return core.Style{
					Width: core.Pct(100), BorderWidth: 1, BorderColor: colors.Line(),
					CornerRadius: 10, Padding: core.Edges{Left: 8, Right: 8, Bottom: 4},
					MinWidth: core.Pt(0),
				}
			},
			Children: []core.Node{
				v.agentPageHeader(cx, get, "inline", func() { p.toggleInline(get()) }),
				v.agentPageBody(cx, get, true),
			},
		}
	})
}

// AgentOverlay mounts fullscreen (and mobile panel) agent UI pages over the conversation.
func (v View) agentPageOverlay(cx *core.Scope) core.Node {
	p := v.Pages
	if p == nil || p.List == nil {
		return core.Group(nil)
	}
	p.ensureScope(cx)
	cx.Cleanup(p.Release)
	desktop := cx.Env().Desktop()
	return core.Dynamic(func(cx *core.Scope) core.Node {
		choice := p.current()
		if choice.ID == "" || (choice.Mode == "panel" && desktop) {
			return core.Group(nil)
		}
		return v.agentPageSurface(cx, choice, false)
	})
}

// AgentPanel renders a panel-mode agent UI page inside the desktop right panel.
func (p *AgentPages) PanelView(cx *core.Scope) core.Node {
	if p == nil || p.List == nil {
		return core.Group(nil)
	}
	p.ensureScope(cx)
	v := View{Pages: p}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		choice := p.current()
		if choice.ID == "" || choice.Mode != "panel" {
			return core.Group(nil)
		}
		return v.agentPageSurface(cx, choice, true)
	})
}

func (v View) agentPageSurface(cx *core.Scope, choice pageChoice, inPanel bool) core.Node {
	p := v.Pages
	colors := nswidgets.ColorsOf(cx)
	get := func() agentui.Meta {
		for _, m := range p.List() {
			if m.ID == choice.ID {
				return m
			}
		}
		return agentui.Meta{}
	}
	cx.OnKey("escape", func() { p.Dismiss() })
	style := func() core.Style {
		base := core.Style{
			Background: colors.Canvas(),
			Padding:    core.Edges{Left: 10, Right: 10, Bottom: 8},
			MinHeight:  core.Pt(0),
		}
		if inPanel {
			return ui.FillRest.Merge(base)
		}
		return base.Merge(core.Style{
			Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0),
		})
	}
	return core.View{
		TestID:    "agent-page-overlay-" + choice.ID,
		StyleFunc: style,
		Children: []core.Node{
			v.agentPageHeader(cx, get, choice.Mode, nil),
			v.agentPageBody(cx, get, false),
		},
	}
}

func (v View) agentPageHeader(cx *core.Scope, get func() agentui.Meta, mode string, toggle func()) core.Node {
	p := v.Pages
	colors := nswidgets.ColorsOf(cx)
	desktop := cx.Env().Desktop()
	notice := core.NewSignal(cx, "")
	title := func() string {
		if t := get().Title; t != "" {
			return t
		}
		return tr("Preview")
	}
	height := core.Points(36)
	if !desktop {
		height = 48
	}
	action := func(op string) func() {
		return func() {
			m := get()
			if p.Call == nil {
				return
			}
			call := p.Call()
			if call == nil {
				return
			}
			q := m.Request(op)
			notice.Set("")
			go func() {
				if _, err := call(q); err != nil {
					cx.Post(func() { notice.Set(err.Error()) })
				}
			}()
		}
	}

	var lead core.Node
	if mode == "inline" {
		expanded := func() bool { return p.inlineExpanded(get()) }
		lead = core.View{
			Role:      core.RoleButton,
			LabelFunc: title,
			OnPress:   func(core.PressEvent) { if toggle != nil { toggle() } },
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pt(height)},
			Children: []core.Node{
				nswidgets.Icon("code", 15, colors.Muted),
				core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
				activityChevron(cx, expanded, colors),
			},
		}
	} else {
		var items []core.Node
		if mode == "fullscreen" && desktop {
			items = append(items, ui.Button{
				Text: tr("Back to chat"), Icon: nswidgets.IconOf("arrow-left"), Variant: ui.ButtonGhost, Size: ui.SizeSmall,
				OnPress: func() { p.Dismiss() },
			})
		} else {
			items = append(items, nswidgets.Icon("code", 15, colors.Muted))
		}
		items = append(items, core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Semibold, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}})
		lead = core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Height: core.Pt(height)}, Children: items}
	}

	moreMenu := core.Dynamic(func(cx *core.Scope) core.Node {
		m := get()
		var items []core.Node
		if m.PinnedProject == "" {
			items = append(items, ui.MenuItem{Text: tr("Pin to project"), OnSelect: action("pin")})
		} else {
			items = append(items, ui.MenuItem{Text: tr("Unpin from project"), OnSelect: action("unpin")})
		}
		if mode == "inline" && m.Status == agentui.Open {
			items = append(items, ui.MenuItem{Text: tr("Close page"), OnSelect: action("close")})
		}
		return ui.Menu{
			Label:    tr("More"),
			Trigger:  ui.Button{Icon: nswidgets.IconOf("dots"), Label: tr("More"), Variant: ui.ButtonGhost, Size: ui.SizeSmall},
			Children: items,
		}
	})

	trailing := core.Dynamic(func(cx *core.Scope) core.Node {
		m := get()
		var controls []core.Node
		if m.Status == agentui.Submitted && mode == "inline" {
			controls = append(controls, nswidgets.MutedText(cx, func() string { return tr("Done") }))
		}
		switch {
		case mode != "inline" && !desktop:
			controls = append(controls, nswidgets.ToolButton("chevron-down", tr("Collapse"), func() { p.Dismiss() }))
		case mode == "panel":
			controls = append(controls,
				nswidgets.ToolButton("arrow-up-right", tr("Expand"), func() { p.selectPage(m.ID, "fullscreen") }),
				nswidgets.ToolButton("x", tr("Collapse"), func() { p.Dismiss() }),
			)
		case mode == "fullscreen":
			controls = append(controls, nswidgets.ToolButton("layout-sidebar-right", tr("Show right panel"), func() { p.selectPage(m.ID, "panel") }))
		default:
			if p.current().ID == m.ID {
				controls = append(controls, nswidgets.ToolButton("chevron-left", tr("Back to chat"), func() { p.Dismiss() }))
			} else {
				controls = append(controls, nswidgets.ToolButton("arrow-up-right", tr("Open"), func() {
					dest := "panel"
					if !desktop {
						dest = "fullscreen"
					}
					p.selectPage(m.ID, dest)
				}))
			}
		}
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink}, Children: controls}
	})

	return core.View{Style: core.Style{FlexShrink: core.NoShrink, Gap: 4}, Children: []core.Node{
		core.View{
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinHeight: core.Pt(height), MinWidth: core.Pt(0)},
			Children: []core.Node{lead, moreMenu, trailing},
		},
		core.Show{When: func() bool { return notice.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Text{ContentFunc: notice.Get, StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: colors.Danger()} }}
		}},
	}}
}

func (v View) agentPageBody(cx *core.Scope, get func() agentui.Meta, inline bool) core.Node {
	p := v.Pages
	mountKey := core.NewMemo(cx, func() pageMount {
		m := get()
		reopen := m.Status != agentui.Open
		if inline {
			if !p.inlineMounted(m) {
				return pageMount{}
			}
		} else if reopen {
			choice := p.current()
			if choice.ID != m.ID || choice.Reopening != m.Version {
				return pageMount{}
			}
		}
		var conn any
		if p.Connection != nil {
			conn = p.Connection()
		}
		dark := false
		if p.Dark != nil {
			dark = p.Dark()
		}
		return pageMount{ID: m.ID, Version: m.Version, Dark: dark, Reopen: reopen, Connection: conn}
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		key := mountKey.Get()
		if key.ID == "" {
			return core.Group(nil)
		}
		sess := p.attach(cx, key)
		var call PageCall
		if p.Call != nil {
			call = p.Call()
		}
		opts := pageSandboxOptions(cx, key.Dark)
		cx.Effect(func() {
			rev := get().Revision
			cx.Untrack(func() {
				sess.load(p.cx, key, call, opts, rev)
			})
		})
		bodyStyle := func() core.Style {
			if inline {
				if p.fold(key.ID).Get().Collapsed {
					return core.Style{Display: core.DisplayNone}
				}
				h := sess.height.Get()
				if h < 80 {
					h = 80
				}
				if h > 520 {
					h = 520
				}
				return core.Style{Width: core.Pct(100), Height: core.Pt(h), MinHeight: core.Pt(80)}
			}
			return ui.FillRest.Merge(core.Style{Width: core.Pct(100)})
		}
		return core.View{
			TestID:    "agent-page-body-" + key.ID,
			StyleFunc: bodyStyle,
			Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					if msg := sess.message.Get(); msg != "" {
						return core.View{
							Style: ui.FillRest.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(12)}),
							Children: []core.Node{
								nswidgets.MutedText(cx, func() string { return msg }),
								ui.Button{Text: tr("Retry"), Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() {
									sess.reset()
									sess.message.Set("")
									sess.load(p.cx, key, call, opts, get().Revision)
								}},
							},
						}
					}
					pageURL := sess.url.Get()
					if pageURL == "" {
						return core.View{
							Style: ui.FillRest.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(16)}),
							Children: []core.Node{
								ui.Spinner{Size: 14},
								nswidgets.MutedText(cx, func() string { return tr("Loading…") }),
							},
						}
					}
					return core.Func(func(cx *core.Scope) core.Node {
						cx.ProvideAccess(agentPageAccess{host: sess.host})
						return core.WebView{
							TestID:          "agent-page-web-" + key.ID,
							Label:           tr("Preview"),
							Incognito:       true,
							AllowNavigation: []string{"127.0.0.1"},
							Source:          core.WebSrc(pageURL),
							Style:           ui.FillRest,
							OnError:         func(err error) { sess.message.Set(err.Error()) },
						}
					})
				}),
			},
		}
	})
}
