package server

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"miya/internal/fsutil"
	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

const maxConnectionHistory = 50

type activeRemoteConn struct {
	conn       *remote.Conn
	info       svcproto.RemoteConnection
	agents     map[string]bool
	probe      bool
	recorded   bool
	historyKey string
}

// ConnectionTracker maintains the live set of connected remote peers and a
// bounded, persisted history of past connections so the host owner can see who
// is currently connected to this machine and who has used it.
type ConnectionTracker struct {
	mu       sync.Mutex
	path     string
	onChange func()
	nextID   atomic.Uint64
	active   map[string]*activeRemoteConn
	history  []svcproto.RemoteHistoryEntry
}

func connectionHistoryPath() string {
	if dir := Dir(); dir != "" {
		return filepath.Join(dir, "connections.json")
	}
	return ""
}

func NewConnectionTracker(path string, onChange func()) *ConnectionTracker {
	t := &ConnectionTracker{
		path:     path,
		onChange: onChange,
		active:   map[string]*activeRemoteConn{},
	}
	t.load()
	return t
}

func (t *ConnectionTracker) load() {
	if t.path == "" {
		return
	}
	data, err := os.ReadFile(t.path)
	if err != nil {
		return
	}
	var saved struct {
		History []svcproto.RemoteHistoryEntry `json:"history"`
	}
	if json.Unmarshal(data, &saved) != nil {
		return
	}
	if len(saved.History) > maxConnectionHistory {
		saved.History = saved.History[:maxConnectionHistory]
	}
	t.history = saved.History
}

func (t *ConnectionTracker) saveLocked() {
	if t.path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0700); err != nil {
		return
	}
	payload := struct {
		History []svcproto.RemoteHistoryEntry `json:"history"`
	}{History: t.history}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	_ = fsutil.WritePrivateFileIfChanged(t.path, append(data, '\n'))
}

func (t *ConnectionTracker) notify() {
	if t != nil && t.onChange != nil {
		t.onChange()
	}
}

func cleanRemoteAddr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "pipe" {
		return ""
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	return strings.Trim(raw, "[]")
}

func sanitizePeerName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, ".local")
	if strings.EqualFold(name, "localhost") || name == "127.0.0.1" {
		return ""
	}
	if len(name) > 80 {
		name = name[:80]
	}
	return name
}

func peerHistoryKey(info svcproto.RemoteConnection) string {
	scope := info.Scope
	if scope == "" {
		scope = "workspace"
	}
	if id := strings.TrimSpace(info.ClientID); id != "" {
		return scope + "|id:" + id
	}
	if name := strings.ToLower(strings.TrimSpace(info.Name)); name != "" {
		return scope + "|name:" + name + "|" + info.Kind
	}
	if addr := strings.TrimSpace(info.RemoteAddr); addr != "" {
		return scope + "|addr:" + addr + "|" + info.Kind
	}
	return scope + "|kind:" + info.Kind + "|" + info.Transport
}

// Track registers a live remote connection and returns a cleanup callback to
// call when the connection ends.
func (t *ConnectionTracker) Track(conn *remote.Conn, scope, defaultKind string) (string, func()) {
	if t == nil {
		return "", func() {}
	}
	now := time.Now().UnixMilli()
	id := fmt.Sprintf("conn-%d-%d", now, t.nextID.Add(1))
	transport := ""
	addr := ""
	if conn != nil {
		transport = conn.Transport()
		addr = cleanRemoteAddr(conn.RemoteAddr())
	}
	entry := &activeRemoteConn{
		conn: conn,
		info: svcproto.RemoteConnection{
			ID:          id,
			Kind:        defaultKind,
			Scope:       scope,
			Transport:   transport,
			RemoteAddr:  addr,
			ConnectedAt: now,
			LastSeenAt:  now,
		},
		agents: map[string]bool{},
	}

	t.mu.Lock()
	t.active[id] = entry
	t.mu.Unlock()

	if conn != nil {
		conn.SetMetaHandler(func(meta remote.PeerMeta) {
			t.Update(id, meta)
		})
	}
	t.notify()

	var once sync.Once
	return id, func() {
		once.Do(func() {
			if conn != nil {
				conn.SetMetaHandler(nil)
			}
			t.finish(id)
		})
	}
}

// Update applies incremental peer identity or live activity updates.
func (t *ConnectionTracker) Update(id string, meta remote.PeerMeta) {
	if t == nil || id == "" {
		return
	}
	now := time.Now().UnixMilli()
	t.mu.Lock()
	entry, ok := t.active[id]
	if !ok {
		t.mu.Unlock()
		return
	}
	changed := false
	if v := strings.TrimSpace(meta.ClientID); v != "" && entry.info.ClientID != v {
		entry.info.ClientID = v
		changed = true
	}
	if v := sanitizePeerName(meta.Name); v != "" && entry.info.Name != v {
		entry.info.Name = v
		changed = true
	}
	if v := strings.TrimSpace(meta.Kind); v != "" && entry.info.Kind != v {
		entry.info.Kind = v
		changed = true
	}
	if v := strings.TrimSpace(meta.OS); v != "" && entry.info.OS != v {
		entry.info.OS = v
		changed = true
	}
	if meta.ClearAct && entry.info.Activity != "" {
		entry.info.Activity = ""
		changed = true
	} else if v := strings.TrimSpace(meta.Activity); v != "" && entry.info.Activity != v {
		entry.info.Activity = v
		changed = true
	}
	if a := strings.TrimSpace(meta.Agent); a != "" {
		if !entry.agents[a] {
			entry.agents[a] = true
			changed = true
		}
		// Any connection that actually invokes an agent is real usage, not a probe.
		if entry.probe {
			entry.probe = false
			changed = true
		}
	}
	if meta.Probe && len(entry.agents) == 0 && entry.info.Activity == "" {
		if !entry.probe {
			entry.probe = true
			changed = true
		}
	}
	entry.info.LastSeenAt = now
	// Persist real connections into history as soon as we learn their identity or agent usage.
	if !entry.probe && (entry.info.Name != "" || entry.info.ClientID != "" || len(entry.agents) > 0) {
		t.upsertHistoryLocked(entry, now, false)
	}
	t.mu.Unlock()
	if changed {
		t.notify()
	}
}

func (t *ConnectionTracker) finish(id string) {
	now := time.Now().UnixMilli()
	t.mu.Lock()
	entry, ok := t.active[id]
	if !ok {
		t.mu.Unlock()
		return
	}
	delete(t.active, id)
	if !entry.probe {
		t.upsertHistoryLocked(entry, now, true)
	}
	t.mu.Unlock()
	t.notify()
}

func (t *ConnectionTracker) upsertHistoryLocked(entry *activeRemoteConn, now int64, closed bool) {
	key := peerHistoryKey(entry.info)
	// If the peer's identity became richer mid-session (e.g. learned ClientID/Name),
	// migrate the entry created earlier for this same session rather than duplicating it.
	idx := -1
	for i := range t.history {
		if t.history[i].Key == key {
			idx = i
			break
		}
	}
	if idx < 0 && entry.historyKey != "" && entry.historyKey != key {
		for i := range t.history {
			if t.history[i].Key == entry.historyKey {
				idx = i
				t.history[i].Key = key
				break
			}
		}
	}
	entry.historyKey = key

	durSec := int64(0)
	if closed && now > entry.info.ConnectedAt {
		durSec = max(1, (now-entry.info.ConnectedAt)/1000)
	}

	var h svcproto.RemoteHistoryEntry
	if idx >= 0 {
		h = t.history[idx]
		if !entry.recorded {
			h.Connections++
			entry.recorded = true
		}
	} else {
		h = svcproto.RemoteHistoryEntry{
			Key:              key,
			Kind:             entry.info.Kind,
			Scope:            entry.info.Scope,
			Connections:      1,
			FirstConnectedAt: entry.info.ConnectedAt,
		}
		entry.recorded = true
	}
	if entry.info.ClientID != "" {
		h.ClientID = entry.info.ClientID
	}
	if entry.info.Name != "" {
		h.Name = entry.info.Name
	}
	if entry.info.Kind != "" {
		h.Kind = entry.info.Kind
	}
	if entry.info.OS != "" {
		h.OS = entry.info.OS
	}
	if entry.info.Transport != "" {
		h.Transport = entry.info.Transport
	}
	if entry.info.RemoteAddr != "" {
		h.RemoteAddr = entry.info.RemoteAddr
	}
	for a := range entry.agents {
		if !slices.Contains(h.Agents, a) {
			h.Agents = append(h.Agents, a)
		}
	}
	sort.Strings(h.Agents)
	h.LastConnectedAt = max(h.LastConnectedAt, now)
	if durSec > 0 {
		h.LastDurationSec = durSec
	}

	if idx >= 0 {
		t.history[idx] = h
	} else {
		t.history = append([]svcproto.RemoteHistoryEntry{h}, t.history...)
	}
	sort.SliceStable(t.history, func(i, j int) bool {
		return t.history[i].LastConnectedAt > t.history[j].LastConnectedAt
	})
	if len(t.history) > maxConnectionHistory {
		t.history = t.history[:maxConnectionHistory]
	}
	t.saveLocked()
}

// Disconnect closes a specific active connection by ID.
func (t *ConnectionTracker) Disconnect(id string) bool {
	if t == nil || id == "" {
		return false
	}
	t.mu.Lock()
	entry, ok := t.active[id]
	var conn *remote.Conn
	if ok {
		conn = entry.conn
	}
	t.mu.Unlock()
	if !ok || conn == nil {
		return false
	}
	_ = conn.Close()
	return true
}

// ClearHistory removes all recorded past connection history.
func (t *ConnectionTracker) ClearHistory() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.history = nil
	t.saveLocked()
	t.mu.Unlock()
	t.notify()
}

// Snapshot returns copies of live (non-probe) connections and persisted history.
func (t *ConnectionTracker) Snapshot() ([]svcproto.RemoteConnection, []svcproto.RemoteHistoryEntry) {
	if t == nil {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	active := make([]svcproto.RemoteConnection, 0, len(t.active))
	for _, e := range t.active {
		if e.probe {
			continue
		}
		active = append(active, e.info)
	}
	sort.SliceStable(active, func(i, j int) bool {
		if active[i].ConnectedAt != active[j].ConnectedAt {
			return active[i].ConnectedAt > active[j].ConnectedAt
		}
		return active[i].ID < active[j].ID
	})
	history := make([]svcproto.RemoteHistoryEntry, len(t.history))
	for i, h := range t.history {
		h.Agents = slices.Clone(h.Agents)
		history[i] = h
	}
	return active, history
}
