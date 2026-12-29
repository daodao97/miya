package desktopui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"miya/internal/chat/model"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
)

var agentPanelKinds = [...]string{"browser", "terminal", "files", "review", "runtime"}

func (app *App) handlePanelRequest(req svcproto.PanelRequest) svcproto.PanelResult {
	if time.Now().After(req.Deadline) || req.Thread <= 0 {
		return panelFailure("This window is no longer showing the requested conversation")
	}
	if req.Layout != nil {
		return app.handleLayoutRequest(req)
	}
	if req.Thread != app.C.State().Active() {
		return panelFailure("This window is no longer showing the requested conversation")
	}
	if app.panelNamespace == "" {
		app.panelNamespace = textutil.NewID()
	}
	p := app.Panel()
	switch req.Action {
	case "list":
		panels := make([]svcproto.PanelInfo, 0, len(p.Surfaces))
		for i, s := range p.Surfaces {
			if s.availableTo(req.Thread) {
				panels = append(panels, app.agentPanelInfo(s, i == p.Active))
			}
		}
		return svcproto.PanelResult{Panels: panels}
	case "open":
		for kind, name := range agentPanelKinds {
			if name == req.Kind {
				return app.agentOpenPanel(p, surfaceKind(kind), req.URL)
			}
		}
		return panelFailure("Choose a panel kind from the tool schema")
	}
	for i, s := range p.Surfaces {
		if s.availableTo(req.Thread) && app.agentPanelID(s) == req.Panel {
			return app.agentPanelAction(p, s, i, req)
		}
	}
	return panelFailure("Panel is unavailable in this conversation. List the panels again.")
}

func (s *PanelSurface) availableTo(thread int) bool {
	return !s.closed && (!s.Kind.conversationOwned() || s.ownerThread == thread)
}

func panelFailure(reason string) svcproto.PanelResult { return svcproto.PanelResult{Error: reason} }

func (app *App) agentPanelID(s *PanelSurface) string {
	return fmt.Sprintf("%s/%d", app.panelNamespace, s.Id)
}

func (app *App) agentPanelInfo(s *PanelSurface, selected bool) svcproto.PanelInfo {
	info := svcproto.PanelInfo{ID: app.agentPanelID(s), Kind: agentPanelKinds[s.Kind], Selected: selected}
	switch s.Kind {
	case surfaceBrowser:
		info.URL = s.loaded
		if s.web != nil && s.web.Page().URL() != "" {
			info.URL = s.web.Page().URL()
		}
		if s.webErr != "" {
			info.State = s.webErr
		}
	case SurfaceTerminal:
		switch {
		case s.Starting:
			info.State = "starting"
		case s.termErr != "":
			info.State = s.termErr
		case s.Term == nil || terminalExited(s.Term):
			info.State = "exited"
		default:
			info.State = "ready"
		}
	}
	return info
}

func (app *App) agentOpenPanel(p *panelState, kind surfaceKind, address string) svcproto.PanelResult {
	if address != "" && (kind != surfaceBrowser || !panelWebURL(address)) {
		return panelFailure("Opening a browser requires an HTTP(S) URL when a URL is supplied")
	}
	app.openSurfaceWithFocus(p, kind, false)
	s := p.Surfaces[p.Active]
	if kind == surfaceBrowser && s.web == nil {
		return panelFailure(s.webErr)
	}
	if address != "" {
		s.address = address
		app.navigate(s)
	}
	info := app.agentPanelInfo(s, true)
	if address != "" && s.webErr == "" {
		info.URL, info.State = address, "navigation requested"
	}
	return svcproto.PanelResult{Panel: &info}
}

func (app *App) agentPanelAction(p *panelState, s *PanelSurface, index int, req svcproto.PanelRequest) svcproto.PanelResult {
	info := app.agentPanelInfo(s, index == p.Active)
	result := svcproto.PanelResult{Panel: &info}
	switch req.Action {
	case "select":
		app.DismissAgentPage()
		s.suppressFocus = true
		p.Active, p.Visible = index, true
		app.Bump()
		info.Selected = true
	case "close":
		if p.Dirty(s) {
			return panelFailure("Save or discard the file changes before closing this panel")
		}
		app.closeSurface(p, index)
		info.State, info.Selected = "closed", false
	case "terminal_read", "terminal_send":
		if s.Kind != SurfaceTerminal || s.Term == nil {
			return panelFailure("Terminal is unavailable or still starting")
		}
		if req.Action == "terminal_send" {
			if terminalExited(s.Term) {
				return panelFailure("Terminal has exited")
			}
			agentTerminalSend(s.Term, req.Text)
		} else {
			value := panelTextTail(agentTerminalText(s.Term))
			result.Text = &value
		}
	default:
		return app.agentBrowserAction(s, req, result)
	}
	return result
}

func panelTextTail(value string) string {
	const maxBytes = 24 << 10
	if len(value) <= maxBytes {
		return value
	}
	start := len(value) - maxBytes
	for start < len(value) && !utf8.RuneStart(value[start]) {
		start++
	}
	return value[start:]
}

func panelWebURL(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https")
}

func (app *App) agentBrowserAction(s *PanelSurface, req svcproto.PanelRequest, result svcproto.PanelResult) svcproto.PanelResult {
	if s.Kind != surfaceBrowser || s.web == nil {
		return panelFailure("Browser is unavailable")
	}
	page := s.web.Page()
	if req.Action == "browser_navigate" {
		if !panelWebURL(req.URL) {
			return panelFailure("Specify an HTTP(S) URL")
		}
		s.address = req.URL
		app.navigate(s)
		if s.webErr != "" {
			return panelFailure(s.webErr)
		}
		result.Panel.URL, result.Panel.State = req.URL, "navigation requested"
		return result
	}
	if !panelWebURL(page.URL()) {
		return panelFailure("Wait for an HTTP(S) page to load in the browser")
	}
	switch req.Action {
	case "browser_reload":
		page.Reload()
		result.Panel.State = "reload requested"
		return result
	case "browser_back", "browser_forward":
		if req.Action == "browser_back" {
			page.GoBack()
		} else {
			page.GoForward()
		}
		result.Panel.State = "navigation requested"
		return result
	}
	arguments, err := json.Marshal(req.PanelAction)
	if err != nil {
		return panelFailure("Invalid browser action")
	}
	ctx, cancel := context.WithDeadline(context.Background(), req.Deadline)
	defer cancel()
	value, err := page.EvalContext(ctx, panelBrowserScript+"("+string(arguments)+")")
	if err != nil {
		return panelFailure("Browser action did not return a result. Read the current page before retrying.")
	}
	if req.Action == "browser_read" {
		var snapshot struct {
			URL      string
			Text     string
			Elements []svcproto.PanelElement
		}
		data, err := json.Marshal(value)
		if err != nil || json.Unmarshal(data, &snapshot) != nil || !panelWebURL(snapshot.URL) {
			return panelFailure("Browser returned an invalid page snapshot")
		}
		text := panelTextTail(strings.TrimSpace(snapshot.Text))
		result.Panel.URL, result.Text, result.Elements = snapshot.URL, &text, snapshot.Elements
	} else if text, ok := value.(string); ok {
		result.Panel.State = text
	} else {
		return panelFailure("Browser returned an invalid action result")
	}
	return result
}

func (app *App) handleLayoutRequest(req svcproto.PanelRequest) svcproto.PanelResult {
	layout := app.ensurePanes()
	if req.Thread != app.C.State().Active() && layout.FindByThread(req.Thread) == nil {
		return panelFailure("This window is no longer showing the requested conversation")
	}
	act := req.Layout
	resolveOptionalThread := func(raw string) (int, error) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return 0, nil
		}
		t, ok := app.resolveThreadURL(raw)
		if !ok || t.ID == 0 {
			return 0, fmt.Errorf("Conversation is unavailable in this workspace")
		}
		return t.ID, nil
	}

	switch act.Action {
	case "read":
		// Pure inspection; no mutation.
	case "split_right", "split_down":
		axis := SplitHorizontal
		if act.Action == "split_down" {
			axis = SplitVertical
		}
		tid, err := resolveOptionalThread(act.Thread)
		if err != nil {
			return panelFailure(err.Error())
		}
		if act.Pane > 0 {
			if n := layout.Find(act.Pane); n == nil || !n.IsLeaf() {
				return panelFailure("Pane ID not found; call layout_read to list open panes")
			}
			app.SplitPane(act.Pane, axis, tid)
		} else {
			app.SplitActivePane(axis, tid)
		}
	case "open_split":
		t, ok := app.resolveThreadURL(strings.TrimSpace(act.Thread))
		if !ok || t.ID == 0 {
			return panelFailure("Conversation is unavailable in this workspace")
		}
		app.OpenThreadInSplitPane(t)
	case "delegation_layout":
		parentID := req.Thread
		if strings.TrimSpace(act.Thread) != "" {
			tid, err := resolveOptionalThread(act.Thread)
			if err != nil {
				return panelFailure(err.Error())
			}
			parentID = tid
		}
		parent := app.C.ThreadWithID(parentID)
		if parent.ID == 0 {
			return panelFailure("Primary conversation not found")
		}
		var specs []DelegationPaneSpec
		if len(act.Threads) > 0 {
			for _, raw := range act.Threads {
				t, ok := app.resolveThreadURL(strings.TrimSpace(raw))
				if !ok || t.ID == 0 {
					return panelFailure("One or more delegated conversations are unavailable in this workspace")
				}
				app.undismissDelegatedPane(parent.ID, t.ID)
				specs = append(specs, DelegationPaneSpec{
					ThreadID:  t.ID,
					Workspace: app.C.ThreadWorkspace(t.ID),
				})
			}
		} else {
			// Clear previous dismissals for this parent when explicitly asked by agent.
			if app.dismissedDelegations != nil {
				delete(app.dismissedDelegations, parent.ID)
			}
			specs = app.activeDelegationPanes(parent)
		}
		if len(specs) == 0 {
			return panelFailure("No delegated subtasks found to display; pass threads or start a task first")
		}
		app.Section = ""
		layout.ApplyDelegationLayout(parent.ID, app.C.ThreadWorkspace(parent.ID), specs)
		if act.Ratio >= paneMinRatio && act.Ratio <= paneMaxRatio && layout.Root != nil && !layout.Root.IsLeaf() {
			layout.Resize(layout.Root.ID, act.Ratio)
		}
		app.bumpPaneTree()
		app.Bump()
	case "grid":
		app.ApplyPaneGrid(act.Rows, act.Cols)
	case "focus":
		if act.Pane > 0 {
			if n := layout.Find(act.Pane); n == nil || !n.IsLeaf() {
				return panelFailure("Pane ID not found; call layout_read to list open panes")
			}
			app.ActivatePane(act.Pane)
		} else {
			t, ok := app.resolveThreadURL(strings.TrimSpace(act.Thread))
			if !ok || t.ID == 0 {
				return panelFailure("Conversation is unavailable in this workspace")
			}
			if existing := layout.FindByThread(t.ID); existing != nil {
				app.ActivatePane(existing.ID)
			} else {
				app.SelectThread(t)
			}
		}
	case "swap":
		if !layout.Swap(act.Pane, act.TargetPane) {
			return panelFailure("Could not swap panes; verify both pane IDs with layout_read")
		}
		app.bumpPaneTree()
		app.Bump()
	case "zoom":
		targetID := act.Pane
		if targetID <= 0 {
			targetID = layout.ActiveID
		}
		if n := layout.Find(targetID); n == nil || !n.IsLeaf() {
			return panelFailure("Pane ID not found; call layout_read to list open panes")
		}
		if !layout.IsMulti() {
			return panelFailure("Zoom requires at least two open panes")
		}
		if act.Zoom != nil {
			if *act.Zoom {
				layout.ZoomedID = targetID
				layout.ActiveID = targetID
			} else {
				layout.ZoomedID = 0
			}
		} else {
			layout.ToggleZoom(targetID)
		}
		app.bumpPaneTree()
		app.Bump()
	case "close":
		targetID := act.Pane
		if targetID <= 0 {
			targetID = layout.ActiveID
		}
		if !layout.IsMulti() {
			return panelFailure("Cannot close the last remaining pane")
		}
		if n := layout.Find(targetID); n == nil || !n.IsLeaf() {
			return panelFailure("Pane ID not found; call layout_read to list open panes")
		}
		app.ClosePane(targetID)
	case "single":
		app.ResetSinglePane()
	default:
		return panelFailure("Unsupported layout action")
	}
	state := app.layoutStateSnapshot()
	return svcproto.PanelResult{Layout: &state}
}

func (app *App) layoutStateSnapshot() svcproto.LayoutState {
	layout := app.ensurePanes()
	layout.Ensure(app.C.Current().ID, app.C.State().Cwd)
	mode := "single"
	if layout.IsMulti() {
		if layout.DelegationOwner > 0 {
			mode = "delegation"
		} else {
			mode = "tiled"
		}
	}
	out := svcproto.LayoutState{
		Mode:       mode,
		ActivePane: layout.ActiveID,
		ZoomedPane: layout.ZoomedID,
	}
	if layout.DelegationOwner > 0 {
		if owner := app.C.ThreadWithID(layout.DelegationOwner); owner.ID != 0 {
			out.DelegationOwner = app.C.ThreadRef(owner).URL()
		}
	}
	for _, leaf := range layout.Leaves() {
		info := svcproto.LayoutPaneInfo{
			ID:        leaf.ID,
			Active:    leaf.ID == layout.ActiveID,
			Zoomed:    leaf.ID == layout.ZoomedID && layout.ZoomedID != 0,
			Delegated: leaf.Delegated,
		}
		tid := leaf.ThreadID
		if info.Active && !layout.IsMulti() {
			tid = app.C.Current().ID
		}
		if tid > 0 {
			if t := app.C.ThreadWithID(tid); t.ID != 0 {
				info.Thread = app.C.ThreadRef(t).URL()
				info.Title = strings.Join(strings.Fields(t.Title), " ")
				info.Agent = model.ThreadAgent(t)
				info.Busy = t.Busy
			}
		}
		out.Panes = append(out.Panes, info)
	}
	return out
}

// Only fixed operations run in the page. Selectors and input are JSON data.
const panelBrowserScript = `(({action, selector, text, expected_url}) => {
  if (!['http:', 'https:'].includes(location.protocol)) throw Error('unsupported page');
  const matches = selector ? document.querySelectorAll(selector) : [];
  if (selector && matches.length !== 1) throw Error('selector must match one element');
  const element = matches[0] || document.body;
  if (!element) throw Error('page is not ready');
  if (action === 'browser_read') {
    const controlSelector = 'a[href], button, input:not([type="hidden"]), textarea, select, [role="button"], [role="link"]';
    const controls = [];
    const candidates = element.matches(controlSelector) ? [element] : element.querySelectorAll(controlSelector);
    for (const control of candidates) {
      if (!control.getClientRects().length || control.matches(':disabled')) continue;
      const parts = [];
      for (let node = control; node; node = node.parentElement) {
        if (node.id && document.querySelectorAll('#' + CSS.escape(node.id)).length === 1) {
          parts.unshift('#' + CSS.escape(node.id));
          break;
        }
        let index = 1;
        for (let sibling = node.previousElementSibling; sibling; sibling = sibling.previousElementSibling) {
          if (sibling.localName === node.localName) index++;
        }
        parts.unshift(CSS.escape(node.localName) + ':nth-of-type(' + index + ')');
      }
      controls.push({selector: parts.join(' > '), role: control.getAttribute('role') || control.localName,
        label: (control.getAttribute('aria-label') || control.labels?.[0]?.innerText || control.innerText || control.getAttribute('placeholder') || '').slice(0, 120)});
      if (controls.length === 64) break;
    }
    return {url: location.href, text: (element.innerText || '').slice(-24576), elements: controls};
  }
  if (expected_url !== location.href) throw Error('page has changed');
  if (!selector || !element.getClientRects().length || element.matches(':disabled')) throw Error('element is unavailable');
  if (action === 'browser_click') {
    element.click();
    return 'clicked';
  }
  if (action === 'browser_fill') {
    const target = element instanceof HTMLTextAreaElement ? HTMLTextAreaElement : HTMLInputElement;
    if (!(element instanceof target) || element.readOnly || (target === HTMLInputElement &&
        !['text', 'search', 'email', 'tel', 'url', 'password', 'number'].includes(element.type))) throw Error('element is not a text field');
    Object.getOwnPropertyDescriptor(target.prototype, 'value').set.call(element, text || '');
    element.dispatchEvent(new Event('input', {bubbles: true}));
    element.dispatchEvent(new Event('change', {bubbles: true}));
    return 'filled';
  }
  throw Error('unsupported action');
})`
