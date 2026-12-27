package nsui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
)

var agentPanelKinds = map[string]surfaceKind{
	"browser":   surfaceBrowser,
	"terminal":  surfaceTerminal,
	"files":     surfaceFiles,
	"review":    surfaceReview,
	"runtime":   surfaceRuntime,
	"worktrees": surfaceWorktrees,
}

func (p *panel) handleAgentPanelRequest(req svcproto.PanelRequest) svcproto.PanelResult {
	if !req.Deadline.IsZero() && time.Now().After(req.Deadline) {
		return panelFailure("Request expired")
	}
	active := 0
	if fn := p.host.State().Active; fn != nil {
		active = fn()
	}
	if req.Thread <= 0 || req.Thread != active {
		return panelFailure("This window is no longer showing the requested conversation")
	}
	if p.namespace == "" {
		p.namespace = textutil.NewID()
	}
	activeID := p.active.GetUntracked()
	surfaces := p.surfaces.GetUntracked()
	switch req.Action {
	case "list":
		out := make([]svcproto.PanelInfo, 0, len(surfaces))
		for _, s := range surfaces {
			if !s.closed {
				out = append(out, p.agentPanelInfo(s, s.id == activeID))
			}
		}
		return svcproto.PanelResult{Panels: out}
	case "open":
		kind, ok := agentPanelKinds[req.Kind]
		if !ok {
			return panelFailure("Choose a panel kind from the tool schema")
		}
		return p.agentOpenPanel(kind, req.URL)
	}
	for _, s := range surfaces {
		if !s.closed && p.agentPanelID(s) == req.Panel {
			return p.agentPanelAction(s, s.id == activeID, req)
		}
	}
	return panelFailure("Panel is unavailable in this conversation. List the panels again.")
}

func panelFailure(reason string) svcproto.PanelResult { return svcproto.PanelResult{Error: reason} }

func (p *panel) agentPanelID(s *surface) string {
	return fmt.Sprintf("%s/%d", p.namespace, s.id)
}

func (p *panel) agentPanelInfo(s *surface, selected bool) svcproto.PanelInfo {
	info := svcproto.PanelInfo{ID: p.agentPanelID(s), Kind: s.kind.key(), Selected: selected}
	switch s.kind {
	case surfaceBrowser:
		info.URL = s.page.GetUntracked()
		if info.URL == "" {
			info.URL = s.loaded.GetUntracked()
		}
		if errText := s.webErr.GetUntracked(); errText != "" {
			info.State = errText
		}
	case surfaceTerminal:
		t := s.term.GetUntracked()
		switch {
		case s.starting.GetUntracked():
			info.State = "starting"
		case s.termErr.GetUntracked() != "":
			info.State = s.termErr.GetUntracked()
		case t == nil || s.exited.GetUntracked():
			info.State = "exited"
		default:
			info.State = "ready"
		}
	}
	return info
}

func (p *panel) agentOpenPanel(kind surfaceKind, address string) svcproto.PanelResult {
	if address != "" && (kind != surfaceBrowser || !panelWebURL(address)) {
		return panelFailure("Opening a browser requires an HTTP(S) URL when a URL is supplied")
	}
	p.openSurface(kind)
	var s *surface
	activeID := p.active.GetUntracked()
	for _, item := range p.surfaces.GetUntracked() {
		if item.id == activeID {
			s = item
			break
		}
	}
	if s == nil {
		return panelFailure("Panel is unavailable")
	}
	if address != "" && kind == surfaceBrowser {
		s.address.Set(address)
		p.navigate(s)
	}
	info := p.agentPanelInfo(s, true)
	if address != "" && s.webErr.GetUntracked() == "" {
		info.URL, info.State = address, "navigation requested"
	}
	return svcproto.PanelResult{Panel: &info}
}

func (p *panel) agentPanelAction(s *surface, selected bool, req svcproto.PanelRequest) svcproto.PanelResult {
	info := p.agentPanelInfo(s, selected)
	result := svcproto.PanelResult{Panel: &info}
	switch req.Action {
	case "select":
		p.active.Set(s.id)
		p.open.Set(true)
		info.Selected = true
	case "close":
		if p.surfaceDirty(s) {
			return panelFailure("Save or discard the file changes before closing this panel")
		}
		p.closeSurface(s.id)
		info.State, info.Selected = "closed", false
	case "terminal_read", "terminal_send":
		if s.kind != surfaceTerminal {
			return panelFailure("Terminal is unavailable or still starting")
		}
		t := s.term.GetUntracked()
		if t == nil {
			return panelFailure("Terminal is unavailable or still starting")
		}
		if req.Action == "terminal_send" {
			if s.exited.GetUntracked() {
				return panelFailure("Terminal has exited")
			}
			t.Send([]byte(req.Text))
		} else {
			value := panelTextTail(t.Text())
			result.Text = &value
		}
	default:
		return p.agentBrowserAction(s, req, result)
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

func (p *panel) agentBrowserAction(s *surface, req svcproto.PanelRequest, result svcproto.PanelResult) svcproto.PanelResult {
	if s.kind != surfaceBrowser || s.web == nil {
		return panelFailure("Browser is unavailable")
	}
	if req.Action == "browser_navigate" {
		if !panelWebURL(req.URL) {
			return panelFailure("Specify an HTTP(S) URL")
		}
		s.address.Set(req.URL)
		p.navigate(s)
		if errText := s.webErr.GetUntracked(); errText != "" {
			return panelFailure(errText)
		}
		result.Panel.URL, result.Panel.State = req.URL, "navigation requested"
		return result
	}
	curURL := s.page.GetUntracked()
	if curURL == "" {
		curURL = s.loaded.GetUntracked()
	}
	if !panelWebURL(curURL) {
		return panelFailure("Wait for an HTTP(S) page to load in the browser")
	}
	switch req.Action {
	case "browser_reload":
		s.web.Reload()
		result.Panel.State = "reload requested"
		return result
	case "browser_back":
		s.web.GoBack()
		result.Panel.State = "navigation requested"
		return result
	case "browser_forward":
		s.web.GoForward()
		result.Panel.State = "navigation requested"
		return result
	}
	arguments, err := json.Marshal(req.PanelAction)
	if err != nil {
		return panelFailure("Invalid browser action")
	}
	deadline := req.Deadline
	if deadline.IsZero() {
		deadline = time.Now().Add(10 * time.Second)
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	type evalRes struct {
		raw string
		err error
	}
	ch := make(chan evalRes, 1)
	s.web.EvaluateContext(ctx, panelBrowserScript+"("+string(arguments)+")", func(out string, evalErr error) {
		ch <- evalRes{raw: out, err: evalErr}
	})
	var got evalRes
	select {
	case got = <-ch:
	case <-ctx.Done():
		return panelFailure("Browser action timed out")
	}
	if got.err != nil {
		return panelFailure("Browser action did not return a result. Read the current page before retrying.")
	}
	if req.Action == "browser_read" {
		var snapshot struct {
			URL      string                  `json:"url"`
			Text     string                  `json:"text"`
			Elements []svcproto.PanelElement `json:"elements"`
		}
		if json.Unmarshal([]byte(got.raw), &snapshot) != nil || !panelWebURL(snapshot.URL) {
			return panelFailure("Browser returned an invalid page snapshot")
		}
		text := panelTextTail(strings.TrimSpace(snapshot.Text))
		result.Panel.URL, result.Text, result.Elements = snapshot.URL, &text, snapshot.Elements
	} else {
		var state string
		if json.Unmarshal([]byte(got.raw), &state) == nil && state != "" {
			result.Panel.State = state
		} else {
			return panelFailure("Browser returned an invalid action result")
		}
	}
	return result
}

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
