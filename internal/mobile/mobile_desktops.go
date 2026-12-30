package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
	"miya/internal/fsutil"
	"miya/internal/icloudsync"
	phonecache "miya/internal/phone/cache"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/service/workspaces"
	"miya/internal/uiruntime"
)

type MobileDesktops struct {
	Version int                  `json:"version"`
	Active  string               `json:"active"`
	Items   []phonecache.Desktop `json:"items"`
}

type desktopPersistence struct {
	Mu       sync.Mutex
	revision atomic.Uint64
}

func (d *MobileDesktops) Remember(raw, name string) (phonecache.Desktop, error) {
	if remote.IsAgentOnlyLink(raw) {
		return phonecache.Desktop{}, errors.New(tr("This code shares agents only. Use it in Miya on a computer."))
	}
	id, err := workspaces.IDFromLink(raw)
	if err != nil {
		return phonecache.Desktop{}, err
	}
	for i := range d.Items {
		if d.Items[i].ID == id {
			if strings.TrimSpace(name) != "" && !d.Items[i].Renamed {
				d.Items[i].Name = strings.TrimSpace(name)
			}
			return d.Items[i], nil
		}
	}
	item := phonecache.Desktop{ID: id, Link: strings.TrimSpace(raw), Name: strings.TrimSpace(name)}
	if item.Name == "" {
		item.Name = fmt.Sprintf(tr("Desktop %d"), len(d.Items)+1)
	}
	d.Version = 1
	d.Items = append(d.Items, item)
	return item, nil
}

// restore re-adds a saved entry, keeping a name the person chose.
func (d *MobileDesktops) restore(item phonecache.Desktop) error {
	saved, err := d.Remember(item.Link, item.Name)
	if err == nil && item.Renamed {
		d.Rename(saved.ID, item.Name)
	}
	if err == nil && len(item.LANAddrs) > 0 {
		d.SetLANAddrs(saved.Link, item.LANAddrs)
	}
	return err
}

// SetLANAddrs remembers the desktop's advertised private LAN addresses,
// returning true when the saved list changed.
func (d *MobileDesktops) SetLANAddrs(link string, addrs []string) bool {
	id, err := workspaces.IDFromLink(link)
	if err != nil {
		return false
	}
	clean := remote.NormalizeLANAddrs(addrs)
	for i := range d.Items {
		if d.Items[i].ID != id {
			continue
		}
		if sameStringSlice(d.Items[i].LANAddrs, clean) {
			return false
		}
		d.Items[i].LANAddrs = clean
		return true
	}
	return false
}

// LANAddrsFor returns a copy of the saved LAN addresses for link.
func (d MobileDesktops) LANAddrsFor(link string) []string {
	id, err := workspaces.IDFromLink(link)
	if err != nil {
		return nil
	}
	for _, item := range d.Items {
		if item.ID == id && len(item.LANAddrs) > 0 {
			return append([]string(nil), item.LANAddrs...)
		}
	}
	return nil
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Rename sets a person-chosen name. An empty name hands the entry back to the
// host name the desktop reports on its next connection.
func (d *MobileDesktops) Rename(id, name string) bool {
	name = strings.TrimSpace(name)
	for i := range d.Items {
		if d.Items[i].ID == id {
			d.Items[i].Renamed = name != ""
			if name != "" {
				d.Items[i].Name = name
			}
			return true
		}
	}
	return false
}

func (d MobileDesktops) find(id string) (phonecache.Desktop, bool) {
	for _, item := range d.Items {
		if item.ID == id {
			return item, true
		}
	}
	return phonecache.Desktop{}, false
}

// A missing registry migrates the old singleton without changing its link,
// so the desktop's existing cache remains available. An empty saved registry
// is intentional and must not resurrect a removed legacy pairing.
func ReadMobileDesktops(store phonecache.SecretStore) (MobileDesktops, bool, error) {
	d := MobileDesktops{Version: 1}
	if store == nil {
		return d, false, nil
	}
	data, err := store.Get(phonecache.DesktopsKey)
	if err == nil {
		var saved MobileDesktops
		if json.Unmarshal(data, &saved) != nil || saved.Version != 1 {
			return d, false, errors.New(tr("Unable to read saved desktops"))
		}
		for _, item := range saved.Items {
			if err := d.restore(item); err != nil {
				return MobileDesktops{Version: 1}, false, errors.New(tr("Invalid saved desktop connection"))
			}
		}
		d.Active = saved.Active
		if _, ok := d.find(d.Active); !ok {
			d.Active = ""
			if len(d.Items) > 0 {
				d.Active = d.Items[0].ID
			}
		}
		return d, false, nil
	}
	if !errors.Is(err, mygo.ErrSecretNotFound) {
		return d, false, errors.New(tr("Unlock your phone and reload desktops"))
	}
	legacy, err := store.Get("desktop-link")
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return d, false, nil
	}
	if err != nil {
		return d, false, errors.New(tr("Unlock your phone and reload the desktop connection"))
	}
	item, err := d.Remember(string(legacy), "")
	if err != nil {
		return d, false, errors.New(tr("Invalid saved desktop connection"))
	}
	d.Active = item.ID
	return d, true, nil
}

func (m *App) SaveDesktops() {
	if !m.Loaded || m.Store == nil || m.desktopLoadFailed {
		return
	}
	m.Desktops.Version = 1
	data, err := json.Marshal(m.Desktops)
	if err != nil {
		return
	}
	store := m.Store
	revision := m.DesktopWrites.revision.Add(1)
	go func() {
		m.DesktopWrites.Mu.Lock()
		defer m.DesktopWrites.Mu.Unlock()
		if revision != m.DesktopWrites.revision.Load() {
			return
		}
		err := store.Set(phonecache.DesktopsKey, data)
		if err == nil {
			// Remove the singleton only after its replacement is durable.
			err = store.Delete("desktop-link")
		}
		uiruntime.RunOnMain(func() {
			if revision != m.DesktopWrites.revision.Load() {
				return
			}
			m.desktopError = ""
			if err != nil {
				m.desktopError = tr("Unable to save desktops. Try again.")
			}
			m.Refresh()
		})
	}()
}

// Restore saved pairings without losing a link opened while Keychain was
// being read during launch.
func (m *App) restoreDesktops(saved MobileDesktops) {
	for _, item := range m.Desktops.Items {
		if _, exists := saved.find(item.ID); !exists {
			_ = saved.restore(item)
		}
	}
	if m.Link != "" {
		name := ""
		if m.Connected {
			name = m.Host
		}
		if item, err := saved.Remember(m.Link, name); err == nil {
			saved.Active = item.ID
			if !m.Connected {
				m.Host = item.Name
			}
		}
	}
	m.Desktops = saved
}

// DesktopName is the current desktop's saved name, which the person may have
// chosen, falling back to the host name it reported.
func (m *App) DesktopName() string {
	for _, item := range m.Desktops.Items {
		if item.Link == m.Link && item.Name != "" {
			return item.Name
		}
	}
	return m.Host
}

// RenameDesktop saves a person-chosen name; an empty one restores the host
// name, at once for the connected desktop.
func (m *App) RenameDesktop(id, name string) {
	item, ok := m.Desktops.find(id)
	if !ok || !m.Desktops.Rename(id, name) {
		return
	}
	if strings.TrimSpace(name) == "" && item.Link == m.Link && m.Connected && m.Host != "" {
		_, _ = m.Desktops.Remember(item.Link, m.Host)
	}
	m.SaveDesktops()
}

func (m *App) CurrentDesktopID() string {
	id, _ := workspaces.IDFromLink(m.Link)
	return id
}

func (m *App) SwitchDesktop(id string) {
	item, ok := m.Desktops.find(id)
	if !ok {
		return
	}
	if item.Link != m.Link || !m.Connected {
		m.Connect(item.Link)
	}
}

func (m *App) RemoveDesktop(id string) {
	item, found := m.Desktops.find(id)
	current := found && item.Link == m.Link || id == m.CurrentDesktopID()
	if m.desktopActionID == id {
		m.desktopActionID = ""
		m.desktopActionsOpen = false
	}
	if m.renamingDesktop == id {
		m.renamingDesktop = ""
	}
	if m.confirmRemoveDesktop == id {
		m.confirmRemoveDesktop = ""
	}
	if !found && !current {
		return
	}
	if current {
		m.DisconnectDesktop(true)
		m.DropDiskCache()
		m.ResetDesktopState()
		m.Link, m.Host, m.Status, m.err = "", "", "", ""
	} else if found {
		remote.ReleaseTunnel(item.Link)
	}
	for i, saved := range m.Desktops.Items {
		if saved.ID == id {
			m.Desktops.Items = append(m.Desktops.Items[:i:i], m.Desktops.Items[i+1:]...)
			break
		}
	}
	if !current && found && m.DataDir != "" {
		m.cacheWork.pending.Wait()
		_ = os.RemoveAll(filepath.Join(m.DataDir, "threads", workspaces.CacheName(item.Link)))
	}
	if session, ok := m.desktopSessions[id]; ok {
		for _, path := range session.Images {
			_ = os.Remove(path)
		}
		delete(m.desktopSessions, id)
	}
	if current {
		m.Desktops.Active = ""
		if len(m.Desktops.Items) > 0 {
			m.Connect(m.Desktops.Items[0].Link)
		} else {
			m.Home()
			m.updateBadge()
		}
	}
	if store, key := m.Store, DesktopUnlockKey(id); store != nil && key != "" {
		gen := m.Generation
		go func() {
			m.DesktopWrites.Mu.Lock()
			err := store.Delete(key)
			m.DesktopWrites.Mu.Unlock()
			if err != nil {
				m.onMain(gen, func() {
					m.desktopError = tr("Connection removed, but the login password could not be deleted from Keychain")
					uiruntime.Invalidate()
				})
			}
		}()
	}
	go func(removedID string) {
		_ = icloudsync.RetireDesktop(removedID)
	}(id)
	m.SaveDesktops()
}

// applySyncedDesktops merges desktops synced via iCloud Keychain into the
// phone's saved desktop list: newly discovered desktops are added with their
// LAN routes, retired desktops are removed, and if no desktop is currently
// connected, the phone connects automatically without scanning a QR code.
func (m *App) applySyncedDesktops(reg icloudsync.Registry) bool {
	if len(reg.Items) == 0 {
		return false
	}
	changed := false
	for _, entry := range reg.Items {
		if entry.RemovedAt > 0 {
			if _, exists := m.Desktops.find(entry.ID); exists {
				m.removeSyncedDesktop(entry.ID)
				changed = true
			}
			continue
		}
		if !entry.Active() {
			continue
		}
		_, existed := m.Desktops.find(entry.ID)
		saved, err := m.Desktops.Remember(entry.Link, entry.Name)
		if err != nil {
			continue
		}
		if !existed {
			changed = true
		}
		if len(entry.LANAddrs) > 0 && m.Desktops.SetLANAddrs(saved.Link, entry.LANAddrs) {
			changed = true
			if saved.Link == m.Link {
				m.route.setLANAddrs(m.Desktops.LANAddrsFor(saved.Link))
			}
		}
	}
	if m.Desktops.Active == "" && len(m.Desktops.Items) > 0 {
		m.Desktops.Active = m.Desktops.Items[0].ID
		changed = true
	}
	if changed {
		m.SaveDesktops()
	}
	if m.Loaded && m.Link == "" {
		if item, ok := m.Desktops.find(m.Desktops.Active); ok {
			m.Connect(item.Link)
		}
	}
	return changed
}

// removeSyncedDesktop removes a desktop retired via iCloud Keychain without
// writing another tombstone back to iCloud.
func (m *App) removeSyncedDesktop(id string) {
	item, found := m.Desktops.find(id)
	if !found {
		return
	}
	current := item.Link == m.Link || id == m.CurrentDesktopID()
	if current {
		m.DisconnectDesktop(true)
		m.DropDiskCache()
		m.ResetDesktopState()
		m.Link, m.Host, m.Status, m.err = "", "", "", ""
	} else {
		remote.ReleaseTunnel(item.Link)
	}
	for i, saved := range m.Desktops.Items {
		if saved.ID == id {
			m.Desktops.Items = append(m.Desktops.Items[:i:i], m.Desktops.Items[i+1:]...)
			break
		}
	}
	if current {
		m.Desktops.Active = ""
		if len(m.Desktops.Items) > 0 {
			m.Desktops.Active = m.Desktops.Items[0].ID
		} else {
			m.Home()
			m.updateBadge()
		}
	}
}

// syncFromICloud reads the shared iCloud Keychain registry off the main thread
// and merges any newly added or updated desktops.
func (m *App) syncFromICloud() {
	if !m.Loaded || m.icloudSyncing {
		return
	}
	m.icloudSyncing = true
	runOnMain := uiruntime.RunOnMain
	go func() {
		reg, err := icloudsync.Load()
		runOnMain(func() {
			m.icloudSyncing = false
			if err != nil {
				return
			}
			m.applySyncedDesktops(reg)
			m.Refresh()
		})
	}()
}

// watchICloudWhileUnpaired polls iCloud Keychain briefly while the phone is on
// the initial pairing screen, so turning on mobile pairing on a Mac under the
// same Apple ID connects automatically without scanning a QR code.
func (m *App) watchICloudWhileUnpaired() {
	if m.Link != "" || m.icloudWatchCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.icloudWatchCancel = cancel
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				reg, err := icloudsync.Load()
				if err != nil {
					if errors.Is(err, icloudsync.ErrUnavailable) {
						uiruntime.RunOnMain(func() {
							if ctx.Err() == nil {
								m.stopICloudWatch()
							}
						})
						return
					}
					continue
				}
				uiruntime.RunOnMain(func() {
					if m.Link != "" {
						m.stopICloudWatch()
						return
					}
					if m.applySyncedDesktops(reg) {
						if m.Link != "" {
							m.stopICloudWatch()
						}
						m.Refresh()
					}
				})
			}
		}
	}()
}

func (m *App) stopICloudWatch() {
	if m.icloudWatchCancel != nil {
		m.icloudWatchCancel()
		m.icloudWatchCancel = nil
	}
}

func (m *App) ResetDesktopState() {
	m.resumeSessionID, m.resumeDesktop, m.lastRecvSeq, m.resumingSession, m.desktopUDP = "", "", 0, false, false
	m.clearFileReferences()
	m.clearWebServices()
	m.WebProject, m.WebPort, m.WebManual = "", "", false
	m.WebRef = model.ThreadRef{}
	m.WebDetails = false
	m.ConversationMenu = false
	m.desktopActionsOpen = false
	m.renamingDesktop = ""
	m.confirmRemoveDesktop = ""
	m.Home()
	m.State, m.Host, m.Selected = phoneproto.State{}, "", ""
	m.Autos = mobileAutomations{}
	m.Memories = MobileMemory{}
	m.Options, m.NewAgent, m.NewProfileID = nil, "", ""
	m.resetPairedAgents()
	m.DesktopNotice = ""
	m.Commands, m.Asked, m.PreviewPaths = nil, nil, nil
	m.resetMarkdownImages()
	m.questionDrafts = nil
	m.approvalID, m.ApprovalFields, m.ApprovalPending, m.readPending = nil, nil, nil, nil
	m.BadgeRevision = 0
	m.resetBackgroundStreamingState()
	m.pushOpen, m.pushOpenRef = 0, remote.Request{}
	m.ExpandedProject, m.projectsExpanded, m.ThreadListExpanded = "", false, nil
	m.DrawerSearch, m.DrawerQuery, m.Menu, m.QuotaOpen = false, "", false, false
	m.DrawerOffset, m.DrawerDragging, m.DrawerVisible = ui.Point{}, false, false
	m.quotaDrawerShown, m.rowPressed = false, false
	m.Viewer = newMobileViewer()
	m.View.C = m.Viewer
	m.View.Groups = conversation.GroupCache{}
	m.View.Lists = map[int]*conversation.ListHandle{}
	m.View.Copied, m.View.Open = map[int]bool{}, map[int]bool{}

	m.FormErrors = map[string]string{}

	m.InlineInput = conversation.InlineThreadInput{}
}

func (m *App) saveDesktopSession() {
	id := m.CurrentDesktopID()
	if id == "" {
		return
	}
	if m.desktopSessions == nil {
		m.desktopSessions = map[string]phonecache.Session{}
	}
	thread := m.Viewer.Current()
	if thread.ServerID != "" && len(thread.Messages) > 0 {
		m.Remember(thread.ServerID, thread.Messages)
	}
	m.desktopSessions[id] = phonecache.Session{Thread: model.ListThread(thread), Selected: m.Selected, Agent: m.NewAgent,
		Draft: m.Draft, Images: append([]string(nil), m.Images...), ExpandedProject: m.ExpandedProject,
		ProjectsExpanded: m.projectsExpanded, ThreadListExpanded: m.ThreadListExpanded}
	m.Images = nil
}

func (m *App) restoreDesktopSession(id string) {
	session, ok := m.desktopSessions[id]
	if !ok {
		return
	}
	delete(m.desktopSessions, id)
	m.Selected, m.NewAgent = session.Selected, session.Agent
	m.ExpandedProject, m.projectsExpanded, m.ThreadListExpanded = session.ExpandedProject, session.ProjectsExpanded, session.ThreadListExpanded
	thread := session.Thread
	if thread.ID != 0 && thread.ServerID != "" {
		for _, project := range m.allPhoneProjects() {
			for _, saved := range project.Threads {
				if saved.ServerID == thread.ServerID && model.ThreadAgent(saved) == model.ThreadAgent(thread) {
					thread = saved
				}
			}
		}
		m.OpenThread(thread)
	}
	m.Draft, m.Images = session.Draft, session.Images
}

// Older desktop versions omit a desktop identifier from notifications.
// Resolve their durable conversation identity against the separate caches;
// never open a coincidentally equal runtime thread ID on another desktop.
func (m *App) desktopForNotification(target remote.Request) string {
	if len(m.Desktops.Items) <= 1 {
		return m.CurrentDesktopID()
	}
	if target.ServerID == "" {
		return ""
	}
	match := ""
	for _, desktop := range m.Desktops.Items {
		state := m.State
		if desktop.Link != m.Link {
			var saved phonecache.SavedState
			if m.DataDir == "" || fsutil.ReadGzipJSON(filepath.Join(m.DataDir, "threads", workspaces.CacheName(desktop.Link), phonecache.StateFile), &saved) != nil {
				continue
			}
			state = saved.State
		}
		found := false
		for _, project := range state.Projects {
			for _, thread := range project.Threads {
				if thread.ServerID == target.ServerID && (target.Agent == "" || model.ThreadAgent(thread) == target.Agent) && (target.Project == "" || project.Path == target.Project) {
					found = true
				}
			}
		}
		if found {
			if match != "" {
				return ""
			}
			match = desktop.ID
		}
	}
	return match
}

func (m *App) OpenNotification(data map[string]string) {
	if !m.Loaded {
		// The tap that launched the app comes before the saved desktops are
		// read, and connecting to them resets the desktop state: finishLoad
		// opens it.
		m.pendingNotification = data
		return
	}
	target := notificationTarget(data)
	id := ""
	if _, ok := m.Desktops.find(data["desktop"]); ok {
		id = data["desktop"]
	} else {
		id = m.desktopForNotification(target)
	}
	if len(m.Desktops.Items) > 1 && id == "" {
		m.DesktopNotice = tr("Select the desktop for this notification")
		m.openDesktopManager()
		return
	}
	if id != "" && id != m.CurrentDesktopID() {
		m.SwitchDesktop(id)
	}
	m.pushOpenRef, m.pushOpen = target, target.Thread
	m.openPushThread()
}
