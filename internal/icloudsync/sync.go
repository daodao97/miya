// Package icloudsync synchronizes paired Miya desktop records across the
// owner's Apple devices via iCloud Keychain (kSecAttrSynchronizable in the
// shared Data Protection Keychain access group), enabling zero-QR discovery
// between Macs, iPhones and iPads signed into the same Apple ID.
package icloudsync

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"miya/internal/appdir"
	"miya/internal/remote"
	"miya/internal/service/workspaces"
)

const (
	// Service, Account and AccessGroup identify the shared iCloud Keychain
	// item across the macOS and iOS bundles of com.daodao.miya.
	Service     = "com.daodao.miya.icloud"
	Account     = "desktops-v1"
	AccessGroup = "XNDA84PBM3.com.daodao.miya"

	registryVersion = 1
	maxSyncedItems  = 32
	tombstoneTTL    = 90 * 24 * time.Hour
)

// ErrUnavailable reports that iCloud Keychain synchronization is not supported
// or not entitled in this build (e.g. non-Apple platforms, isolated dev runs,
// or macOS builds without a provisioning profile).
var ErrUnavailable = errors.New("icloudsync: unavailable")

// ErrNotFound reports that no synced desktop registry exists yet.
var ErrNotFound = errors.New("icloudsync: not found")

// Desktop is one paired desktop entry stored in iCloud Keychain.
type Desktop struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Link      string   `json:"link"`
	LANAddrs  []string `json:"lanAddrs,omitempty"`
	UpdatedAt int64    `json:"updatedAt"`
	RemovedAt int64    `json:"removedAt,omitempty"`
}

// Active reports whether the desktop has not been retired or removed.
func (d Desktop) Active() bool {
	return d.RemovedAt == 0 && d.Link != "" && d.ID != ""
}

// Registry is the versioned document stored in iCloud Keychain.
type Registry struct {
	Version int       `json:"version"`
	Items   []Desktop `json:"items"`
}

// Backend reads and writes raw bytes in the synchronized keychain store.
type Backend interface {
	Read(service, account, accessGroup string) ([]byte, error)
	Write(service, account, accessGroup string, data []byte) error
}

var (
	backendMu sync.Mutex
	backend   Backend = defaultBackend()
	nowFunc           = time.Now
)

// SetBackend swaps the storage backend (used by tests).
func SetBackend(b Backend) func() {
	backendMu.Lock()
	old := backend
	backend = b
	backendMu.Unlock()
	return func() {
		backendMu.Lock()
		backend = old
		backendMu.Unlock()
	}
}

func currentBackend() Backend {
	backendMu.Lock()
	defer backendMu.Unlock()
	return backend
}

func disabled() bool {
	return appdir.Isolated()
}

// Load reads the synchronized desktop registry from iCloud Keychain.
func Load() (Registry, error) {
	if disabled() {
		return Registry{Version: registryVersion}, ErrUnavailable
	}
	b := currentBackend()
	if b == nil {
		return Registry{Version: registryVersion}, ErrUnavailable
	}
	data, err := b.Read(Service, Account, AccessGroup)
	if errors.Is(err, ErrNotFound) {
		return Registry{Version: registryVersion}, nil
	}
	if err != nil {
		return Registry{Version: registryVersion}, err
	}
	var reg Registry
	if err := json.Unmarshal(data, &reg); err != nil || reg.Version != registryVersion {
		return Registry{Version: registryVersion}, nil
	}
	return normalizeRegistry(reg, nowFunc()), nil
}

// Save writes reg to iCloud Keychain after merging with any newer state
// already synced from other devices.
func Save(reg Registry) error {
	if disabled() {
		return ErrUnavailable
	}
	b := currentBackend()
	if b == nil {
		return ErrUnavailable
	}
	now := nowFunc()
	existing, err := Load()
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	merged := Merge(existing, reg, now)
	data, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	return b.Write(Service, Account, AccessGroup, data)
}

// PublishDesktop advertises or updates one desktop in iCloud Keychain so other
// Apple devices on the same Apple ID discover and connect to it automatically.
func PublishDesktop(link, name string, lanAddrs []string) error {
	id, err := workspaces.IDFromLink(link)
	if err != nil {
		return err
	}
	now := nowFunc().UnixMilli()
	entry := Desktop{
		ID:        id,
		Name:      strings.TrimSpace(name),
		Link:      strings.TrimSpace(link),
		LANAddrs:  remote.NormalizeLANAddrs(lanAddrs),
		UpdatedAt: now,
	}
	return Save(Registry{Version: registryVersion, Items: []Desktop{entry}})
}

// RetireDesktop tombstones a desktop (e.g. after Reset or Remove) so other
// devices on the same Apple ID stop re-adding the revoked pairing.
func RetireDesktop(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	now := nowFunc().UnixMilli()
	entry := Desktop{
		ID:        id,
		UpdatedAt: now,
		RemovedAt: now,
	}
	return Save(Registry{Version: registryVersion, Items: []Desktop{entry}})
}

// Merge combines two registries by ID, keeping the entry with the newer
// timestamp (breaking ties toward removals or non-empty LAN routes).
func Merge(a, b Registry, now time.Time) Registry {
	byID := make(map[string]Desktop, len(a.Items)+len(b.Items))
	add := func(d Desktop) {
		d = sanitizeDesktop(d)
		if d.ID == "" {
			return
		}
		prev, ok := byID[d.ID]
		if !ok {
			byID[d.ID] = d
			return
		}
		byID[d.ID] = pickNewer(prev, d)
	}
	for _, d := range a.Items {
		add(d)
	}
	for _, d := range b.Items {
		add(d)
	}
	items := make([]Desktop, 0, len(byID))
	for _, d := range byID {
		items = append(items, d)
	}
	return normalizeRegistry(Registry{Version: registryVersion, Items: items}, now)
}

func sanitizeDesktop(d Desktop) Desktop {
	d.ID = strings.TrimSpace(d.ID)
	d.Name = strings.TrimSpace(d.Name)
	d.Link = strings.TrimSpace(d.Link)
	if d.Link != "" {
		id, err := workspaces.IDFromLink(d.Link)
		if err != nil {
			d.Link = ""
		} else if d.ID == "" {
			d.ID = id
		}
	}
	d.LANAddrs = remote.NormalizeLANAddrs(d.LANAddrs)
	if d.RemovedAt > 0 {
		d.Link = ""
		d.LANAddrs = nil
		if d.UpdatedAt < d.RemovedAt {
			d.UpdatedAt = d.RemovedAt
		}
	}
	return d
}

func pickNewer(a, b Desktop) Desktop {
	if b.UpdatedAt > a.UpdatedAt {
		return b
	}
	if a.UpdatedAt > b.UpdatedAt {
		return a
	}
	// Tie-break: tombstone wins over active; otherwise prefer the copy with LANAddrs.
	if b.RemovedAt > a.RemovedAt {
		return b
	}
	if a.RemovedAt > b.RemovedAt {
		return a
	}
	if len(b.LANAddrs) > len(a.LANAddrs) {
		return b
	}
	return a
}

func normalizeRegistry(reg Registry, now time.Time) Registry {
	cutoff := now.Add(-tombstoneTTL).UnixMilli()
	items := make([]Desktop, 0, len(reg.Items))
	for _, raw := range reg.Items {
		d := sanitizeDesktop(raw)
		if d.ID == "" {
			continue
		}
		if d.RemovedAt > 0 && d.RemovedAt < cutoff {
			continue
		}
		if d.RemovedAt == 0 && d.Link == "" {
			continue
		}
		items = append(items, d)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].UpdatedAt != items[j].UpdatedAt {
			return items[i].UpdatedAt > items[j].UpdatedAt
		}
		return items[i].ID < items[j].ID
	})
	if len(items) > maxSyncedItems {
		items = items[:maxSyncedItems]
	}
	return Registry{Version: registryVersion, Items: items}
}
