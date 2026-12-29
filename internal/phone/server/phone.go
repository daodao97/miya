// Package server is the background service's side of the phone connection
// that needs no controller: where its state lives, whether pairing is on,
// the message deltas it sends and the images a phone uploads.
package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"

	"miya/internal/appdir"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/fsutil"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

func HasHistory(t model.Thread) bool { return len(t.Messages) > 0 || t.HistoryLoaded }

func Dir() string {
	if os.Getenv("MIYA_DIR") != "" || appdir.Isolated() {
		return filepath.Join(appdir.Dir(), "remote")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".codex", "quickgui-remote")
}

func prefsPath(agentOnly bool) string {
	if dir := Dir(); dir != "" {
		if agentOnly {
			dir = remote.AgentStateDir(dir)
		}
		return filepath.Join(dir, "phone.json")
	}
	return ""
}

func LoadEnabled() bool       { return loadEnabled(false) }
func LoadAgentsEnabled() bool { return loadEnabled(true) }

func loadEnabled(agentOnly bool) bool {
	var prefs struct {
		Enabled bool `json:"enabled"`
	}
	data, err := os.ReadFile(prefsPath(agentOnly))
	return err == nil && json.Unmarshal(data, &prefs) == nil && prefs.Enabled
}

func persistEnabled(agentOnly, enabled bool) error {
	path := prefsPath(agentOnly)
	if path == "" {
		return os.ErrNotExist
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, _ := json.Marshal(map[string]bool{"enabled": enabled})
	return fsutil.WritePrivateFileIfChanged(path, data)
}

// ThreadSync is what one phone holds of the conversation it watches,
// as the service's windows have theirs (svcPeer.diff).
type ThreadSync struct {
	cwd    string
	images map[string]bool
	files  map[string]bool
	sent   map[int]uint64
	order  []int
	meta   []byte
	fresh  bool
}

// NewThreadSync starts from what the phone said it holds; without it
// the first update replaces the phone's copy.
func NewThreadSync(have []remote.Seen) *ThreadSync {
	s := &ThreadSync{sent: map[int]uint64{}, fresh: len(have) == 0}
	for _, h := range have {
		s.sent[h.ID] = h.FP
		s.order = append(s.order, h.ID)
	}
	return s
}

// SetCwd sets the workspace directory used to resolve relative file links in
// messages synced to the phone.
func (s *ThreadSync) SetCwd(cwd string) {
	if s != nil {
		s.cwd = cwd
	}
}

// Files returns the desktop file paths explicitly referenced in the
// conversation last synced to the phone.
func (s *ThreadSync) Files() []string {
	if s == nil || len(s.files) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.files))
	for f := range s.files {
		out = append(out, f)
	}
	return out
}

// MessageRemoteFiles returns every desktop file path explicitly referenced by m
// via image attachments, Markdown links/images, or Codex file citations.
func MessageRemoteFiles(cwd string, m model.Message) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(link string) {
		if file, ok := msgfmt.RemoteFileLink(cwd, link); ok && file != "" && !seen[file] {
			seen[file] = true
			out = append(out, file)
		}
	}
	for _, src := range MessageImageSources(m) {
		add(src)
	}
	addMarkdown := func(text string) {
		if text == "" {
			return
		}
		if !strings.ContainsAny(text, "[<") && !strings.Contains(text, "codex-file-citation") {
			return
		}
		if strings.Contains(text, "codex-file-citation") {
			text = msgfmt.FormatCitationsForCopy(text)
		}
		doc := parser.Parse(text)
		for i := 0; i < doc.Len(); i++ {
			for _, in := range doc.Inlines(i) {
				if (in.Kind != parser.Link && in.Kind != parser.Image) || in.Pending || in.Dest == "" {
					continue
				}
				add(in.Dest)
			}
		}
	}
	addMarkdown(m.Content)
	if m.Presentation != nil && m.Presentation.Content != "" && m.Presentation.Content != m.Content {
		addMarkdown(m.Presentation.Content)
	}
	return out
}

// HasImage reports whether the conversation last synced shows image src.
func (s *ThreadSync) HasImage(src string) bool {
	if s.images[src] {
		return true
	}
	if canon := phoneproto.CanonicalLocalImageURI(src); canon != "" {
		return s.images[canon]
	}
	return false
}

// Update returns the delta that brings the phone to t and records it as sent.
func (s *ThreadSync) Update(t model.Thread) (phoneproto.ThreadDelta, bool) {
	msgs := t.Messages
	t.Messages, t.Draft = nil, ""
	meta, _ := json.Marshal(t)
	d := phoneproto.ThreadDelta{Thread: t, Reset: s.fresh, Order: make([]int, len(msgs))}
	if t.Loading && len(msgs) == 0 {
		// Resuming for a send can temporarily expose only thread metadata.
		// Keep the phone's history until the loaded messages replace it.
		d.Order = append([]int{}, s.order...)
		if !s.fresh && bytes.Equal(meta, s.meta) {
			return phoneproto.ThreadDelta{}, false
		}
		s.fresh, s.meta = false, meta
		return d, true
	}
	s.images = make(map[string]bool)
	s.files = make(map[string]bool)
	for _, m := range msgs {
		for _, source := range MessageImageSources(m) {
			s.images[source] = true
		}
		for _, file := range MessageRemoteFiles(s.cwd, m) {
			s.files[file] = true
		}
	}
	same := !s.fresh && len(msgs) == len(s.order)
	for i, m := range msgs {
		d.Order[i] = m.ID
		if same && s.order[i] != m.ID {
			same = false
		}
		if fp := svcproto.MessageFingerprint(m); s.sent[m.ID] != fp {
			s.sent[m.ID] = fp
			d.Changed = append(d.Changed, m)
		}
	}
	if same && len(d.Changed) == 0 && bytes.Equal(meta, s.meta) {
		return phoneproto.ThreadDelta{}, false
	}
	s.fresh, s.order, s.meta = false, d.Order, meta
	return d, true
}
