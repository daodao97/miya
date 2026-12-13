package agentui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miya/internal/chat/model"
)

func owner(t *testing.T) Owner {
	return Owner{Ref: model.ThreadRef{Source: strings.Repeat("a", 32), Backend: "codex", SessionID: "session", ProfileID: "codex-default"}, Workspace: t.TempDir(), Item: "tool1"}
}

func eventually(t *testing.T, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !predicate() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestWaitSubmitAndHistory(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, nil)
	o := owner(t)
	submitted := make(chan Result, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		v, _ := s.Run(ctx, o, "show_ui", Args{HTML: "<div>value</div>", Wait: true})
		submitted <- v
	}()
	eventually(t, func() bool { return len(s.List()) == 1 && s.List()[0].Waiting })
	m := s.List()[0]
	if m.Display != "inline" || m.Version != 1 || m.Item != o.Item {
		t.Fatal(m)
	}
	if _, err := s.Run(ctx, o, "update_ui", Args{ID: m.ID, Wait: true}); err == nil {
		t.Fatal("concurrent wait accepted")
	}
	q := m.Request("emit")
	q.Name = "changed"
	q.Data = json.RawMessage(`true`)
	if _, err := s.Client(q); err != nil {
		t.Fatal(err)
	}
	q = m.Request("submit")
	q.Data = json.RawMessage(`{"choice":"blue"}`)
	if _, err := s.Client(q); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Client(q); err == nil {
		t.Fatal("repeated submission accepted")
	}
	select {
	case res := <-submitted:
		if res.Status != Submitted || string(res.Data) != string(q.Data) || len(res.Events) != 1 {
			t.Fatalf("unexpected response: %+v", res)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	active, err := s.Run(ctx, o, "show_ui", Args{HTML: "<script>active()</script>"})
	if err != nil {
		t.Fatal(err)
	}
	s.Stop()
	restored := New(dir, nil)
	defer restored.Stop()
	if len(restored.List()) != 2 {
		t.Fatal(restored.List())
	}
	if _, err = restored.Client(q); err == nil {
		t.Fatal("history accepted a submission")
	}
	if _, err = restored.Client(Request{ID: active.ID, Version: 1, Action: "submit"}); err == nil {
		t.Fatal("live page revived")
	}
	if r, err := restored.Run(ctx, o, "update_ui", Args{ID: m.ID}); err != nil || string(r.Data) != string(q.Data) {
		t.Fatal(r, err)
	}
	if r, err := restored.Client(m.Request("read")); err != nil || r.Document.HTML != "<div>value</div>" {
		t.Fatal(r, err)
	}
	// Merely checking an answer must not start another interaction.
	if got, err := restored.Run(ctx, o, "update_ui", Args{ID: m.ID, Wait: true}); err != nil || got.Status != Submitted || string(got.Data) != string(q.Data) {
		t.Fatal(got, err)
	}
	if _, err := restored.Client(m.Request("reopen")); err != nil {
		t.Fatal(err)
	}
	reopened := restored.List()[0]
	if reopened.Status != Open || reopened.Version <= m.Version || reopened.Waiting {
		t.Fatal(reopened)
	}
	if _, err := restored.Client(q); err == nil {
		t.Fatal("old window submitted into a new interaction")
	}
	if got, err := restored.Run(ctx, o, "update_ui", Args{ID: m.ID}); err != nil || string(got.Data) != string(q.Data) {
		t.Fatal("opening a page lost the previous answer", got, err)
	}
	second := reopened.Request("submit")
	second.Data = json.RawMessage(`{"choice":"green"}`)
	if _, err := restored.Client(second); err != nil {
		t.Fatal(err)
	}
	if got, err := restored.Run(ctx, o, "update_ui", Args{ID: m.ID}); err != nil || got.Status != Submitted || string(got.Data) != string(second.Data) {
		t.Fatal(got, err)
	}
	if err = restored.End(o.Ref, true); err != nil {
		t.Fatal(err)
	}
	if len(restored.List()) != 0 || len(New(dir, nil).List()) != 0 {
		t.Fatal("thread deletion retained private data")
	}
}

func TestReopenSavedPage(t *testing.T) {
	for _, status := range []string{Closed, History} {
		t.Run(status, func(t *testing.T) {
			dir, o := t.TempDir(), owner(t)
			const html = `<canvas></canvas><script src="view.js"></script>`
			const js = `miya.emit("ready", miya.data)`
			for name, data := range map[string]string{"view.html": html, "view.js": js} {
				if err := os.WriteFile(filepath.Join(o.Workspace, name), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			s := New(dir, nil)
			_, err := s.Run(t.Context(), o, "show_ui", Args{
				Path: "view.html", Assets: []string{"view.js"}, Display: "fullscreen", Data: json.RawMessage(`{"hour":21}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			original := s.List()[0]
			if status == Closed {
				if _, err := s.Client(original.Request("close")); err != nil {
					t.Fatal(err)
				}
			}
			s.Stop()
			if err := os.Remove(filepath.Join(o.Workspace, "view.js")); err != nil {
				t.Fatal(err)
			}
			s = New(dir, nil)
			defer s.Stop()
			if s.List()[0].Status != status {
				t.Fatal(s.List())
			}
			if _, err := s.Client(original.Request("reopen")); err != nil {
				t.Fatal(err)
			}
			m := s.List()[0]
			if m.ID != original.ID || m.Status != Open || m.Version != original.Version+1 || m.Display != "inline" {
				t.Fatal(m)
			}
			if _, err := s.Client(original.Request("close")); err == nil {
				t.Fatal("old window closed a reopened page")
			}
			got, err := s.Client(m.Request("read"))
			if err != nil || got.Document.HTML != html || string(got.Document.Assets["view.js"]) != js || string(got.Document.Data) != `{"hour":21}` {
				t.Fatal(got, err)
			}
			event := m.Request("emit")
			event.Name, event.Data = "time", json.RawMessage(`6`)
			if _, err := s.Client(event); err != nil {
				t.Fatal(err)
			}
			update := Args{ID: m.ID, Data: json.RawMessage(`{"hour":6}`), WaitEvent: true}
			result, err := s.Run(t.Context(), o, "update_ui", update)
			if err != nil || len(result.Events) != 1 || result.Events[0].Name != "time" {
				t.Fatal(result, err)
			}
			data, err := s.Client(m.Request("data"))
			if err != nil || data.Revision <= got.Revision || string(data.Document.Data) != string(update.Data) {
				t.Fatal(data, err)
			}
			if _, err := s.Client(m.Request("close")); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Run(t.Context(), o, "update_ui", Args{ID: m.ID, Data: json.RawMessage(`{"hour":12}`)}); err != nil {
				t.Fatal(err)
			}
			updated := s.List()[0]
			doc, err := s.Client(updated.Request("read"))
			if err != nil || updated.Status != Open || updated.Version != m.Version+1 || doc.Document.HTML != html || string(doc.Document.Data) != `{"hour":12}` {
				t.Fatal(updated, doc, err)
			}
		})
	}
}

func TestEventAndDataVersions(t *testing.T) {
	o := owner(t)
	s := New("", nil)
	defer s.Stop()
	res, err := s.Run(t.Context(), o, "show_ui", Args{HTML: "first"})
	if err != nil {
		t.Fatal(err)
	}
	m := s.List()[0]
	if _, err = s.Run(t.Context(), o, "update_ui", Args{ID: m.ID, Data: json.RawMessage(`[1,2]`)}); err != nil {
		t.Fatal(err)
	}
	if data, err := s.Client(m.Request("data")); err != nil || data.Document.HTML != "" || string(data.Document.Data) != "[1,2]" || s.List()[0].Revision != 1 {
		t.Fatal(data, err)
	}
	for i := 0; i < 40; i++ {
		if _, err = s.Client(Request{ID: res.ID, Version: 1, Action: "emit", Name: "value"}); err != nil {
			t.Fatal(err)
		}
	}
	res, err = s.Run(t.Context(), o, "update_ui", Args{ID: m.ID, WaitEvent: true, After: 39})
	if err != nil || res.Cursor != 40 || len(res.Events) != 1 || res.Events[0].Seq != 40 || s.List()[0].Waiting {
		t.Fatal(res, err)
	}
	other := o
	other.Ref.ProfileID = "work"
	if _, err = s.Run(t.Context(), other, "close_ui", Args{ID: m.ID}); err == nil {
		t.Fatal("wrong profile closed a page")
	}
	if len(ForThread(s.List(), o.Ref.Source, model.Thread{ServerID: o.Ref.SessionID, Agent: "codex"})) != 1 || len(ForThread(s.List(), o.Ref.Source, model.Thread{ServerID: o.Ref.SessionID, Agent: "codex", ProfileID: "work"})) != 0 {
		t.Fatal("bad profile match")
	}
	if _, err = s.Run(t.Context(), o, "update_ui", Args{ID: m.ID, HTML: "second"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Client(m.Request("close")); err == nil {
		t.Fatal("old version acted on replacement")
	}
	if res, err = s.Run(t.Context(), o, "close_ui", Args{ID: m.ID}); err != nil || res.Status != Closed {
		t.Fatal(res, err)
	}
}

func TestCanceledWaitAndTurnEnd(t *testing.T) {
	for _, stop := range []bool{false, true} {
		s := New("", nil)
		o := owner(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := s.Run(ctx, o, "show_ui", Args{HTML: "abc", Wait: true}); done <- err }()
		eventually(t, func() bool { return len(s.List()) == 1 })
		if stop {
			if err := s.End(o.Ref, false); err != nil {
				t.Fatal(err)
			}
		} else {
			cancel()
		}
		select {
		case err := <-done:
			if stop && err != nil || !stop && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("wait hung")
		}
		if s.List()[0].Waiting || s.List()[0].Status != Closed {
			t.Fatal(s.List())
		}
		cancel()
		s.Stop()
	}
}

func TestFileScopeAndRefresh(t *testing.T) {
	o := owner(t)
	s := New("", nil)
	defer s.Stop()
	for _, raw := range []string{`{}`, `{"html":"x","path":"x.html"}`, `{"path":"../x.html"}`, `{"path":"/etc/x.html"}`, `{"path":"x.html","assets":["../code.js"]}`, `{"path":"x.html","assets":["secret.txt"]}`, `{"html":"x","waitForEvent":true,"waitForResponse":true}`, `{"html":"x","display":"bad"}`, `{"html":"x","other":true}`} {
		if _, err := Parse("show_ui", json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(o.Workspace, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("view.html", "view")
	write("code.js", "before")
	outside := filepath.Join(t.TempDir(), "other.html")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(o.Workspace, "link.html")); err == nil {
		if _, err = s.Run(t.Context(), o, "show_ui", Args{Path: "link.html"}); err == nil {
			t.Fatal("followed link outside workspace")
		}
	}
	a, err := Parse("show_ui", json.RawMessage(`{"path":"view.html","assets":["code.js"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Run(t.Context(), o, "show_ui", a); err != nil {
		t.Fatal(err)
	}
	write("code.js", "after")
	eventually(t, func() bool { return s.List()[0].Version > 1 })
	reply, err := s.Client(s.List()[0].Request("read"))
	if err != nil || string(reply.Document.Assets["code.js"]) != "after" {
		t.Fatal(reply, err)
	}
}

func TestPinnedHistoryKeepsDocumentAndOwner(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, nil)
	o := owner(t)
	_, err := s.Run(context.Background(), o, "show_ui", Args{HTML: "<p>Report</p>", Title: "Report"})
	if err != nil {
		t.Fatal(err)
	}
	page := s.List()[0]
	if _, err = s.Client(page.Request("close")); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Client(page.Request("pin")); err != nil {
		t.Fatal(err)
	}
	s.Stop()
	s = New(dir, nil)
	defer s.Stop()
	th := model.Thread{ID: 7, ServerID: o.Ref.SessionID, Agent: o.Ref.Backend, ProfileID: o.Ref.ProfileID}
	pins := func(path string) []Shortcut { return Pinned(s.List(), o.Ref.Source, path, []model.Thread{th}) }
	if got := pins(o.Workspace); len(got) != 1 || got[0].ThreadID != 7 || got[0].Page.Status != Closed {
		t.Fatalf("pins: %+v", got)
	}
	th.ProfileID = "other"
	if len(pins(o.Workspace)) != 0 {
		t.Fatal("cross-profile pin")
	}
	th.ProfileID = o.Ref.ProfileID
	if len(pins(o.Workspace+"/other")) != 0 {
		t.Fatal("cross-project pin")
	}
	if _, err = s.Client(page.Request("unpin")); err != nil || len(pins(o.Workspace)) != 0 {
		t.Fatal("unpin", err)
	}
	if v, err := s.Client(page.Request("read")); err != nil || v.Document.HTML != "<p>Report</p>" {
		t.Fatal("document lost", err)
	}
}
