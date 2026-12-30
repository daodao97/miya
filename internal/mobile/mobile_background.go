package mobile

import (
	"fmt"
	"runtime"
	"strconv"
	"time"

	"github.com/egoist/mygo"

	"miya/internal/chat/model"
	"miya/internal/notification"
)

// completionHapticMaxAge bounds foreground completion haptics so catching up
// on an older reply after iOS suspended the process does not vibrate late.
const completionHapticMaxAge = 15 * time.Second

func (m *App) os() string {
	if m.platformOS != "" {
		return m.platformOS
	}
	return runtime.GOOS
}

func (m *App) acquireKeepRunning(reason string) func() {
	if m.keepRunningFn != nil {
		return m.keepRunningFn(reason)
	}
	return mygo.Power.KeepRunning(reason)
}

func (m *App) hasActiveStreamWork() bool {
	if m.Cancel == nil || m.Link == "" {
		return false
	}
	if m.Sending || m.sending != nil {
		return true
	}
	for _, p := range m.Outbox {
		if p != nil && p.failure == "" && !p.echoed {
			return true
		}
	}
	if m.Open != 0 {
		if cur := m.Viewer.Current(); cur.ID == m.Open && cur.Busy {
			return true
		}
	}
	for _, p := range m.allPhoneProjects() {
		for _, t := range p.Threads {
			if t.Busy && t.Automation == "" {
				return true
			}
		}
	}
	return false
}

// updateStreamKeepRunning holds an iOS background execution assertion
// (UIApplication.beginBackgroundTask via mygo.Power.KeepRunning, ~30s) while
// a response is actively streaming after the app enters the background.
// Releasing it on foreground return or completion resets the host task cleanly
// for the next background transition.
func (m *App) updateStreamKeepRunning() {
	want := m.os() == "ios" && m.background && m.hasActiveStreamWork()
	if want && m.streamKeepRunning == nil {
		m.streamKeepRunning = m.acquireKeepRunning("miya-background-stream")
	} else if !want && m.streamKeepRunning != nil {
		if m.background {
			m.FlushCache(true)
		}
		release := m.streamKeepRunning
		m.streamKeepRunning = nil
		release()
	}
}

func (m *App) resetBackgroundStreamingState() {
	m.observedBusy = nil
	m.submittedTurns = nil
	m.completedNotified = nil
	m.updateStreamKeepRunning()
}

func (m *App) recordMobileSubmittedThread(id int) {
	if id == 0 {
		return
	}
	if m.submittedTurns == nil {
		m.submittedTurns = map[int]int64{}
	}
	m.submittedTurns[id] = time.Now().UnixMilli()
}

func phoneCompletionKey(t model.Thread) string {
	if t.ServerID != "" {
		return model.ThreadAgent(t) + "\x00" + t.ServerID
	}
	if t.ID != 0 {
		return fmt.Sprintf("id:%d", t.ID)
	}
	return ""
}

func (m *App) isOpenThread(t model.Thread) bool {
	if m.Open == 0 {
		return false
	}
	if t.ID != 0 && t.ID == m.Open {
		return true
	}
	cur := m.Viewer.Current()
	return cur.ServerID != "" && t.ServerID != "" && cur.ServerID == t.ServerID && model.ThreadAgent(cur) == model.ThreadAgent(t)
}

func (m *App) hasActiveRemotePush() bool {
	if m.PushDisabled {
		return false
	}
	if m.pushLive {
		return true
	}
	return m.pushToken != "" && m.pushError == ""
}

func (m *App) playCompletionHaptic(failed bool) {
	if m.completionHaptic != nil {
		m.completionHaptic(failed)
		return
	}
	os := m.os()
	if os != "ios" && os != "android" {
		return
	}
	if failed {
		mygo.Haptics.Error()
		return
	}
	mygo.Haptics.Success()
}

func (m *App) deliverLocalCompletionNotice(n notification.LiveMessage) {
	if m.localNoticeFn != nil {
		m.localNoticeFn(n)
		return
	}
	if m.win == nil {
		return
	}
	m.showLiveNotice(n)
}

func (m *App) observePhoneStateActivity() {
	for _, p := range m.allPhoneProjects() {
		for _, t := range p.Threads {
			m.observeThreadActivity(t, p.Path)
		}
	}
	m.updateStreamKeepRunning()
}

func (m *App) observeThreadActivity(t model.Thread, projectPath string) {
	key := phoneCompletionKey(t)
	if key == "" {
		return
	}
	idKey := ""
	if t.ID != 0 {
		idKey = fmt.Sprintf("id:%d", t.ID)
	}
	if t.Busy {
		if m.observedBusy == nil {
			m.observedBusy = map[string]model.Thread{}
		}
		m.observedBusy[key] = t
		if idKey != "" && idKey != key {
			delete(m.observedBusy, idKey)
		}
		return
	}

	var old model.Thread
	wasBusy := false
	if m.observedBusy != nil {
		if prev, ok := m.observedBusy[key]; ok {
			old, wasBusy = prev, true
			delete(m.observedBusy, key)
		}
		if idKey != "" && idKey != key {
			if prev, ok := m.observedBusy[idKey]; ok {
				if !wasBusy {
					old, wasBusy = prev, true
				}
				delete(m.observedBusy, idKey)
			}
		}
	}

	wasSubmitted := false
	if t.ID != 0 && m.submittedTurns != nil {
		if sentAt, ok := m.submittedTurns[t.ID]; ok {
			if t.CompletedAtMs > 0 && t.CompletedAtMs >= sentAt {
				wasSubmitted = true
				delete(m.submittedTurns, t.ID)
			} else if t.StoppedByUser() {
				delete(m.submittedTurns, t.ID)
			}
		}
	}

	if (!wasBusy && !wasSubmitted) || t.CompletedAtMs <= 0 || t.StoppedByUser() {
		return
	}
	if t.Automation != "" && !m.isOpenThread(t) {
		return
	}
	if m.completedNotified != nil && m.completedNotified[key] == t.CompletedAtMs {
		return
	}
	if m.completedNotified == nil {
		m.completedNotified = map[string]int64{}
	}
	m.completedNotified[key] = t.CompletedAtMs

	if !m.background {
		if !m.isOpenThread(t) {
			return
		}
		// Avoid vibrating for an old completion caught up after process suspension.
		if t.CompletedAtMs >= 1_000_000_000_000 && time.Since(time.UnixMilli(t.CompletedAtMs)) > completionHapticMaxAge {
			return
		}
		m.playCompletionHaptic(t.Status != "")
		return
	}

	// Background completion arrived live over the paired stream (e.g. during
	// iOS's ~30s background keep-running window). If desktop remote push is
	// unavailable, post a local notification so the phone still vibrates and
	// alerts without duplicating APNs/live push when those are active.
	if m.PushDisabled || m.hasActiveRemotePush() {
		return
	}
	old.Busy = true
	notice, ok := notification.Completion(old, t)
	if !ok {
		return
	}
	if projectPath == "" && t.ID != 0 {
		if _, p := m.find(t.ID); p.Path != "" {
			projectPath = p.Path
		}
	}
	notice.InProject(projectPath)
	data := map[string]string{
		"thread":   strconv.Itoa(t.ID),
		"serverId": t.ServerID,
		"agent":    model.ThreadAgent(t),
		"project":  projectPath,
	}
	if desktop := m.CurrentDesktopID(); desktop != "" {
		data["desktop"] = desktop
	}
	m.deliverLocalCompletionNotice(notification.LiveMessage{
		ID:    notice.ID,
		Title: notice.Title,
		Body:  notice.Body,
		Group: "miya-tasks",
		Data:  data,
	})
}
