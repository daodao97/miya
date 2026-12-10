// Package geminiweb adapts an existing Gemini Chrome conversation to Miya.
package geminiweb

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	chattext "miya/internal/chat/text"
	"miya/internal/interaction"
	"miya/internal/runtime/tracker"
	"miya/internal/textutil"
	"miya/locales"
)

type State struct {
	URL, Binary, Problem string
	Enabled              bool
}

type Host interface {
	agent.Workspace
	State() State
	SetURL(string)
	FindSession(string) model.Thread
	Run(int) *Run
	SetRun(int, *Run)
	RemoveThread(int, string)
}

type Run struct{ cancel context.CancelFunc }

type Adapter struct{ host Host }

func New(host Host) *Adapter { return &Adapter{host: host} }

var _ agent.Adapter = (*Adapter)(nil)

func (*Adapter) ID() string                                      { return catalog.GeminiWeb }
func (b *Adapter) Name() string                                  { return model.AgentName(b.ID()) }
func (b *Adapter) Icon() catalog.Icon                            { return catalog.For(b.ID()).Icon }
func (*Adapter) Caps() catalog.Capabilities                      { return catalog.Capabilities{} }
func (*Adapter) Discover()                                       {}
func (*Adapter) Reconnect()                                      {}
func (b *Adapter) Ready() bool                                   { return b.host.State().Binary != "" }
func (*Adapter) ModelChoices() []string                          { return nil }
func (*Adapter) ModelOptions() []agent.ModelOption               { return nil }
func (*Adapter) ModelLabel(v string) string                      { return v }
func (*Adapter) Model() string                                   { return "" }
func (*Adapter) EffortChoices() []string                         { return nil }
func (*Adapter) Effort() string                                  { return "" }
func (*Adapter) SetModel(string)                                 {}
func (*Adapter) SetEffort(string)                                {}
func (*Adapter) Reply(interaction.Request, interaction.Response) {}
func (*Adapter) Runtime(model.Thread) tracker.SnapshotSource     { return tracker.SnapshotSource{} }
func (*Adapter) Steer(model.Thread, model.SendRequest) bool      { return false }
func (*Adapter) CanRewind(model.Thread, model.Message) bool      { return false }
func (*Adapter) Rewind(model.Thread, model.Message, string)      {}

func (b *Adapter) Commands(string, bool) agent.CommandCatalog {
	return agent.DefaultCommands(b.ID())
}

func (b *Adapter) RunCommand(int, string, string) (int, string) {
	return 0, b.Name() + locales.T(" does not support this command.")
}

func (b *Adapter) Problem() (string, bool) {
	s := b.host.State()
	if s.Binary == "" {
		return textutil.FirstNonEmpty(s.Problem, locales.T("gemini-web CLI not found.")), false
	}
	if s.URL != "" && NormalizeURL(s.URL) == "" {
		return locales.T("Enter a Gemini conversation URL."), false
	}
	return "", false
}

func (b *Adapter) Settings() []agent.Setting {
	return []agent.Setting{{
		ID: "gemini-web-url", Title: locales.T("Gemini conversation URL"),
		Help:        locales.T("Leave empty to start a new Gemini conversation automatically, or enter a Gemini start/conversation URL. Review tool approvals in Gemini."),
		Placeholder: DefaultStartURL,
		Value:       func() string { return b.host.State().URL }, Save: b.host.SetURL,
		Status: func() (string, bool) {
			message, _ := b.Problem()
			return message, message != ""
		},
	}}
}

func (b *Adapter) Open(t model.Thread) {
	if t.HistoryLoaded || t.Busy {
		return
	}
	messages, err := History(t.ServerID)
	b.host.Update(t.ID, func(t *model.Thread) {
		if err != nil {
			t.Status = err.Error()
			return
		}
		for i := range messages {
			messages[i].ID = b.host.NextID()
		}
		t.Messages, t.Loaded, t.HistoryLoaded = messages, true, true
		t.Status = ""
	})
}

func (b *Adapter) Stop(t model.Thread) {
	if run := b.host.Run(t.ID); run != nil {
		b.host.Update(t.ID, func(t *model.Thread) { t.StopRequested = true })
		run.cancel()
	}
}

func (b *Adapter) Suspend(t model.Thread) { b.Stop(t) }

func (b *Adapter) Archive(t model.Thread) {
	b.Stop(t)
	b.host.SetRun(t.ID, nil)
	b.host.RemoveThread(t.ID, t.ServerID)
}

func (b *Adapter) Delete(t model.Thread) {
	b.Archive(t)
	if path := historyPath(t.ServerID); path != "" {
		_ = os.Remove(path)
	}
}

func (b *Adapter) Send(req model.SendRequest) int {
	c := b.host
	if req.ExecutionID != "" || len(req.Attachments) != 0 {
		c.SetStatus(locales.T("Gemini Web currently supports interactive text messages."))
		return 0
	}
	s := c.State()
	t := c.ThreadWithID(req.ThreadID)
	if t.ID == 0 && !s.Enabled {
		return 0
	}
	if s.Binary == "" {
		message, _ := b.Problem()
		c.SetStatus(message)
		return 0
	}
	project := textutil.FirstNonEmpty(req.Project, c.Cwd())
	if t.ID == 0 {
		session := ConversationID(s.URL)
		if session != "" {
			t = c.FindSession(session)
			if t.ID != 0 && c.ThreadWorkspace(t.ID) != project {
				c.SetStatus(locales.T("This Gemini conversation is already linked to another Miya project."))
				return 0
			}
			if t.ID == 0 {
				t = model.Thread{ID: c.NextID(), Agent: b.ID(), ServerID: session, Resumed: true,
					Title: msgfmt.ConversationTitle("", chattext.PromptTitle(req.Text), ""), Project: filepath.Base(project)}
				c.AddThread(project, t)
			}
		} else {
			t = model.Thread{ID: c.NextID(), Agent: b.ID(), Resumed: true, Loaded: true, HistoryLoaded: true,
				Title: msgfmt.ConversationTitle("", chattext.PromptTitle(req.Text), ""), Project: filepath.Base(project)}
			c.AddThread(project, t)
		}
	}
	if t.Busy {
		c.Enqueue(t.ID, req)
		return t.ID
	}
	if !t.HistoryLoaded {
		if t.ServerID == "" {
			t.Loaded, t.HistoryLoaded = true, true
		} else {
			b.Open(t)
			t = c.ThreadWithID(t.ID)
			if !t.HistoryLoaded {
				c.SetStatus(t.Status)
				return 0
			}
		}
	}

	targetURL := ConversationURL(t.ServerID)
	expectedID := t.ServerID
	if targetURL == "" {
		targetURL = StartURL(s.URL)
		expectedID = ""
	}

	now := time.Now().UnixMilli()
	turnID := textutil.NewID()
	message := model.Message{ID: c.NextID(), Role: "user", Content: req.Text, Parts: req.Parts,
		From: req.From, TurnID: turnID, SentAtMs: now}
	t.Messages = append(append([]model.Message(nil), t.Messages...), message)
	if t.ServerID != "" {
		if err := saveHistory(t); err != nil {
			c.SetStatus(err.Error())
			return 0
		}
	}
	ctx, cancel := context.WithTimeout(c.Context(), 3*time.Minute)
	run := &Run{cancel: cancel}
	c.SetRun(t.ID, run)
	c.Update(t.ID, func(thread *model.Thread) {
		msgfmt.ResetTurnOutput(thread)
		thread.Messages, thread.TurnID = t.Messages, turnID
		thread.Busy, thread.StopRequested = true, false
		thread.StartedAtMs, thread.CompletedAtMs = now, 0
		thread.LastActivityAt, thread.LastOutputAtMs = now, now
		thread.Status = locales.T("Waiting for Gemini Web…")
	})
	go func() {
		reply, sessionID, err := ask(ctx, s.Binary, targetURL, expectedID, req.Text)
		stopped := ctx.Err() == context.Canceled
		cancel()
		c.Dispatch(func() { b.finish(t.ID, run, reply, sessionID, err, stopped) })
	}()
	return t.ID
}

func (b *Adapter) finish(id int, run *Run, reply, sessionID string, err error, stopped bool) {
	c := b.host
	if c.Run(id) != run {
		return
	}
	c.SetRun(id, nil)
	now := time.Now().UnixMilli()
	c.Update(id, func(t *model.Thread) {
		t.Busy = false
		t.CompletedAtMs, t.LastActivityAt, t.LastOutputAtMs = now, now, now
		t.Status = ""
		if err == nil && sessionID != "" && t.ServerID == "" {
			t.ServerID = sessionID
		}
		message := model.Message{ID: c.NextID(), TurnID: t.TurnID, SentAtMs: now}
		if err == nil {
			message.Role, message.Kind, message.Content = "assistant", "agentMessage", reply
			message.Status, message.CompletedAtMs = "completed", now
		} else {
			t.StopRequested = true
			message.Role, message.Content = "error", err.Error()
			if stopped || err == context.DeadlineExceeded {
				message.Content = locales.T("Stopped waiting for Gemini Web. Check Chrome before sending again.")
			}
			t.Status = message.Content
		}
		t.Messages = append(append([]model.Message(nil), t.Messages...), message)
		if t.ServerID != "" {
			if err := saveHistory(*t); err != nil {
				t.Status = err.Error()
				t.StopRequested = true
			}
		}
	})
}
