package notification

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"miya/internal/apns"
	"miya/internal/chat/model"
	"miya/internal/textutil"
)

type Unread struct {
	Key      string `json:"key"`
	Thread   string `json:"thread"`
	ServerID string `json:"serverId,omitempty"`
	Agent    string `json:"agent,omitempty"`
	Project  string `json:"project,omitempty"`
	NoticeID string `json:"noticeId"`
	Version  uint64 `json:"version"`
	// Category is set for a learnable notice; Banner and Silenced say whether
	// it alerted or arrived as a badge by a learned rule.
	Category string `json:"category,omitempty"`
	Banner   bool   `json:"banner,omitempty"`
	Silenced bool   `json:"silenced,omitempty"`
}
type PhoneState struct {
	Revision uint64   `json:"revision"`
	Unread   []Unread `json:"unread"`
}
type deviceUnread struct {
	Revision uint64            `json:"revision"`
	Threads  map[string]Unread `json:"threads"`
}

func (n Notice) UnreadKey() string {
	if n.ServerID != "" {
		data, _ := json.Marshal([]string{n.Agent, n.Project, n.ServerID})
		return string(data)
	}
	return "thread:" + n.Thread
}
func (h *Hub) unreadDeviceLocked(id string) *deviceUnread {
	if h.unread == nil {
		h.unread = map[string]*deviceUnread{}
	}
	if h.unread[id] == nil {
		h.unread[id] = &deviceUnread{Threads: map[string]Unread{}}
	}
	if h.unread[id].Threads == nil {
		h.unread[id].Threads = map[string]Unread{}
	}
	return h.unread[id]
}
func (h *Hub) persistUnreadLocked() {
	if h.storageDir == "" {
		return
	}
	b, err := json.Marshal(h.unread)
	if err != nil {
		h.lastError = err.Error()
		return
	}
	if err = os.MkdirAll(h.storageDir, 0700); err == nil {
		path := filepath.Join(h.storageDir, "push-unread.json")
		if err = os.WriteFile(path+".tmp", b, 0600); err == nil {
			err = os.Rename(path+".tmp", path)
		}
	}
	if err != nil {
		h.lastError = "Failed to save unread status: " + err.Error()
	}
}
func (h *Hub) State(id string) PhoneState {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.notificationStateLocked(id)
}
func (h *Hub) notificationStateLocked(id string) PhoneState {
	d := h.unreadDeviceLocked(id)
	out := PhoneState{Revision: d.Revision, Unread: make([]Unread, 0, len(d.Threads))}
	for _, u := range d.Threads {
		out.Unread = append(out.Unread, u)
	}
	sort.Slice(out.Unread, func(i, j int) bool { return out.Unread[i].Version < out.Unread[j].Version })
	return out
}
func (h *Hub) MarkRead(id, key string, version uint64) PhoneState {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.unreadDeviceLocked(id)
	if u, ok := d.Threads[key]; ok && version != 0 && u.Version <= version {
		h.reactLocked(u, true)
		delete(d.Threads, key)
		h.badgeChangedLocked(id, d)
		h.persistUnreadLocked()
	}
	return h.notificationStateLocked(id)
}

func (h *Hub) badgeChangedLocked(id string, d *deviceUnread) {
	d.Revision++
	if r, ok := h.devices[id]; ok && !r.Disabled && (r.Token != "" || r.Live) {
		select {
		case h.queue <- pushDelivery{Registration: r, BadgeOnly: true}:
		default:
			h.lastError = "Notification queue is full"
		}
	}
}

// The desktop tracks a session across projects and sidebar ID changes.
func (u Unread) desktopKey() string {
	return (Notice{Thread: u.Thread, ServerID: u.ServerID, Agent: textutil.FirstNonEmpty(u.Agent, model.AgentCodex)}).UnreadKey()
}

// Completion embeds the completed turn's time in its ID. This also identifies
// persisted notices from before desktop reads cleared phone badges.
func (u Unread) completionTime() int64 {
	stamp, ok := strings.CutPrefix(u.NoticeID, "miya-"+u.Thread+"-")
	if !ok {
		return 0
	}
	v, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// ReconcileCompletions repairs badges left by earlier versions or a restart
// between the two unread file writes. Only stable conversation IDs survive
// restarts. Approvals and automation reports have independent read state.
func (h *Hub) ReconcileCompletions(unread map[string]int64) {
	if unread == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := false
	for id, d := range h.unread {
		if d == nil {
			continue
		}
		before := len(d.Threads)
		for key, u := range d.Threads {
			if u.ServerID != "" && u.completionTime() > 0 && unread[u.desktopKey()] == 0 {
				delete(d.Threads, key)
			}
		}
		if len(d.Threads) != before {
			h.badgeChangedLocked(id, d)
			changed = true
		}
	}
	if changed {
		h.persistUnreadLocked()
	}
}

// Notification counts are absolute and recomputed at delivery time. A retry
// or a delayed alert can never restore an already-read conversation's badge.
func (h *Hub) notificationFor(d pushDelivery) (apns.Notification, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.devices[d.Registration.ID]
	if !ok || r.Disabled || r.Token != d.Registration.Token || r.Live != d.Registration.Live {
		return apns.Notification{}, false
	}
	state := h.unreadDeviceLocked(r.ID)
	count := len(state.Threads)
	current, unread := state.Threads[d.Notice.UnreadKey()]
	badgeOnly := d.BadgeOnly || !unread || current.Version != d.Version
	n := apns.Notification{DeviceToken: r.Token, Expiration: time.Now().Add(time.Hour), Payload: apns.Payload{Badge: &count}}
	if badgeOnly {
		n.CollapseID = "miya-badge"
		n.Payload.Silent = true
		return n, true
	}
	n.CollapseID = d.Notice.ID
	n.Payload.ID, n.Payload.Title, n.Payload.Body, n.Payload.Group = d.Notice.ID, d.Notice.Title, d.Notice.Body, "miya-tasks"
	n.Payload.Data = map[string]string{"thread": d.Notice.Thread, "serverId": d.Notice.ServerID, "agent": d.Notice.Agent, "project": d.Notice.Project, "revision": strconv.FormatUint(state.Revision, 10)}
	if r.Desktop != "" {
		n.Payload.Data["desktop"] = r.Desktop
	}
	return n, true
}

func (h *Hub) MarkAllRead(id string, version uint64) PhoneState {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.unreadDeviceLocked(id)
	changed := false
	for key, u := range d.Threads {
		if version != 0 && u.Version <= version {
			h.reactLocked(u, false)
			delete(d.Threads, key)
			changed = true
		}
	}
	if changed {
		h.badgeChangedLocked(id, d)
		h.persistUnreadLocked()
	}
	return h.notificationStateLocked(id)
}

// Matches reports whether u is t's unread state: by its backend session when
// it has one, else by its window-local ID.
func (u Unread) Matches(t model.Thread) bool {
	if u.ServerID != "" {
		return u.ServerID == t.ServerID && textutil.FirstNonEmpty(u.Agent, model.AgentCodex) == model.ThreadAgent(t)
	}
	return u.Thread == strconv.Itoa(t.ID)
}
