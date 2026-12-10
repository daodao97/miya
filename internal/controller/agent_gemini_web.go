package controller

import (
	"strings"

	"miya/internal/agent/catalog"
	"miya/internal/agent/geminiweb"
	"miya/internal/chat/model"
	"miya/internal/prefs"
	svcproto "miya/internal/service/protocol"
)

const geminiWebURLKey = "geminiWebURL"

type geminiWebState struct {
	url, binary, problem string
	runs                 map[int]*geminiweb.Run
}

type geminiWebHost struct{ agentWorkspace }

func (c *Controller) geminiWebAdapter() *geminiweb.Adapter {
	return geminiweb.New(geminiWebHost{agentWorkspace{c}})
}

func (h geminiWebHost) State() geminiweb.State {
	binary, problem := h.agentBinary(catalog.GeminiWeb)
	return geminiweb.State{URL: h.geminiWeb.url, Binary: binary, Problem: problem, Enabled: h.AgentEnabled(catalog.GeminiWeb)}
}

func (h geminiWebHost) SetURL(raw string) { h.setGeminiWebURL(raw) }

func (c *Controller) setGeminiWebURL(raw string) {
	raw = strings.TrimSpace(raw)
	url := geminiweb.NormalizeURL(raw)
	if raw != "" && url == "" {
		c.SetStatus(tr("Enter a Gemini conversation URL."))
		return
	}
	if c.Remote != nil {
		c.forward("geminiWebURL", url)
		return
	}
	c.geminiWeb.url = url
	prefs.Save(geminiWebURLKey, url)
	c.refreshAgentAccounts()
	c.stateChanged()
}

func (h geminiWebHost) FindSession(id string) model.Thread {
	find := func(threads []model.Thread) model.Thread {
		for _, t := range threads {
			if t.Agent == catalog.GeminiWeb && t.ServerID == id {
				return t
			}
		}
		return model.Thread{}
	}
	if t := find(h.Threads()); t.ID != 0 {
		return t
	}
	for path, threads := range h.ProjectCache {
		if path != h.Cwd() {
			if t := find(threads); t.ID != 0 {
				return t
			}
		}
	}
	return model.Thread{}
}

func (h geminiWebHost) Run(id int) *geminiweb.Run { return h.geminiWeb.runs[id] }

func (h geminiWebHost) SetRun(id int, run *geminiweb.Run) {
	if run == nil {
		delete(h.geminiWeb.runs, id)
		return
	}
	if h.geminiWeb.runs == nil {
		h.geminiWeb.runs = map[int]*geminiweb.Run{}
	}
	h.geminiWeb.runs[id] = run
}

func (h geminiWebHost) RemoveThread(id int, session string) { h.removeThreadLocal(id, session) }

func (c *Controller) geminiWebServiceState() *svcproto.GeminiWebState {
	binary, problem := c.agentBinary(catalog.GeminiWeb)
	return &svcproto.GeminiWebState{URL: c.geminiWeb.url, Binary: binary, Problem: problem}
}

func (c *Controller) applyGeminiWebServiceState(s *svcproto.GeminiWebState) {
	if s == nil {
		s = &svcproto.GeminiWebState{}
	}
	c.geminiWeb.url, c.geminiWeb.binary, c.geminiWeb.problem = s.URL, s.Binary, s.Problem
}
