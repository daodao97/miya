// Package workspaces keeps the desktop's workspaces, this Mac and the remote
// servers it has paired with, and connects a window to a server's service.
package workspaces

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"miya/internal/appdir"
	"miya/internal/fsutil"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/locales"
)

var errProtocolVersion = errors.New("Server protocol version is incompatible. Update both the Miya desktop client and server.")

func ConnectRemoteService(link string) (*svcclient.Client, svcproto.State, error) {
	return ConnectRemoteServiceContext(context.Background(), link)
}

func ConnectRemoteServiceContext(parent context.Context, link string) (*svcclient.Client, svcproto.State, error) {
	if remote.IsAgentOnlyLink(link) {
		return nil, svcproto.State{}, agentOnlyError()
	}
	return connect(parent, link, false, false)
}

func agentOnlyError() error {
	return errors.New(locales.T("This code shares agents only. Use it in Paired computers."))
}

// ConnectAgent opens a turn or catalog connection without fetching the
// remote window's entire state. Pairing and heartbeats are the usual ones.
func ConnectAgent(parent context.Context, link string) (*svcclient.Client, error) {
	cl, _, err := connect(parent, link, true, false)
	return cl, err
}

func connectAgentProbe(parent context.Context, link string) (*svcclient.Client, error) {
	cl, _, err := connect(parent, link, true, true)
	return cl, err
}

// AgentConnectionMessage is shared by discovery and chat. Older services can
// speak the same desktop protocol but lack the dedicated agent operations.
// Only show known messages: dial errors can include private pairing details.
func AgentConnectionMessage(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, errProtocolVersion) {
		return locales.T("Server protocol version is incompatible. Update both the Miya desktop client and server.")
	}
	if needsAgentUpdate(err) {
		return locales.T("The remote Miya service needs an update to run paired agents. If Miya is already up to date, retry once background tasks finish.")
	}
	return locales.T("Cannot reach the agent computer. Check that it is online and paired, then retry.")
}

func needsAgentUpdate(err error) bool {
	return err != nil && (errors.Is(err, errProtocolVersion) ||
		err.Error() == fmt.Sprintf("unknown operation %q", svcproto.AgentHelloOp) ||
		err.Error() == fmt.Sprintf("unknown operation %q", svcproto.AgentCatalogOp))
}

// handshake checks the paired desktop protocol without loading a window's
// projects or conversations. The caller owns the returned connection.
func handshake(ctx context.Context, link, op string, probe bool) (*svcclient.Client, error) {
	if err := PrepareIdentity(); err != nil {
		return nil, err
	}
	wire, err := remote.ConnectService(ctx, link)
	if err != nil {
		return nil, err
	}
	cl := svcclient.NewWireClient(wire)
	stopCancel := context.AfterFunc(ctx, cl.Close)
	defer stopCancel()
	var hello svcproto.Hello
	if err = cl.Call(op, localClientIdentity(probe), &hello); err == nil && hello.Version != svcproto.Version {
		err = errProtocolVersion
	}
	if err != nil {
		cl.Close()
		if !errors.Is(err, errProtocolVersion) && err.Error() != svcproto.AgentOnlyMessage {
			remote.ReleaseTunnel(link)
		}
		return nil, err
	}
	return cl, nil
}

var (
	remoteHeartbeatInterval    = 15 * time.Second
	remoteHeartbeatFreshWindow = 20 * time.Second
	remoteHeartbeatMaxMisses   = 2
	remoteHeartbeatProbe       = func(cl *svcclient.Client, op string) error { return cl.Call(op, nil, nil) }
)

func runHeartbeat(cl *svcclient.Client, op, link string) {
	ticker := time.NewTicker(remoteHeartbeatInterval)
	defer ticker.Stop()
	missed := 0
	for {
		select {
		case <-cl.Done():
			return
		case <-ticker.C:
			err := remoteHeartbeatProbe(cl, op)
			if err == nil {
				missed = 0
				continue
			}
			if !cl.Connected() {
				return
			}
			// Inbound state or message frames prove the peer is still sending;
			// a single slow hello behind a busy executor or large push must not
			// tear down an active session or fail an in-flight submit.
			if wire := cl.Wire(); wire != nil {
				if last := wire.LastInbound(); !last.IsZero() && time.Since(last) < remoteHeartbeatFreshWindow {
					missed = 0
					continue
				}
			}
			missed++
			if missed < remoteHeartbeatMaxMisses {
				log.Printf("miya: remote service heartbeat delayed (%d/%d): %v", missed, remoteHeartbeatMaxMisses, err)
				continue
			}
			log.Printf("miya: remote service heartbeat failed (%d consecutive): %v", missed, err)
			cl.Close()
			remote.ReleaseTunnel(link)
			return
		}
	}
}

func connect(parent context.Context, link string, agentOnly, probe bool) (*svcclient.Client, svcproto.State, error) {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	op := "hello"
	if agentOnly {
		op = svcproto.AgentHelloOp
	}
	cl, err := handshake(ctx, link, op, probe)
	if err != nil {
		if err.Error() == svcproto.AgentOnlyMessage {
			err = agentOnlyError()
		}
		return nil, svcproto.State{}, err
	}
	stopCancel := context.AfterFunc(ctx, cl.Close)
	defer stopCancel()
	var state svcproto.State
	if !agentOnly {
		err = cl.Call("state", nil, &state)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		cl.Close()
		remote.ReleaseTunnel(link)
		return nil, svcproto.State{}, err
	}
	// A client never compares executable paths, replaces, or starts a remote
	// service. Deployment and process supervision belong to the server.
	go runHeartbeat(cl, op, link)
	return cl, state, nil
}

var Identity struct {
	sync.Once
	err error
}

func PrepareIdentity() error {
	Identity.Do(func() {
		if err := os.MkdirAll(appdir.Dir(), 0700); err != nil {
			Identity.err = err
			return
		}
		path := filepath.Join(appdir.Dir(), "desktop-client-secret")
		secret, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			secret = make([]byte, 32)
			if _, err = rand.Read(secret); err == nil {
				err = fsutil.WritePrivateFile(path, secret)
			}
		}
		if err == nil && len(secret) != 32 {
			err = errors.New("Invalid desktop connection identity file")
		}
		if err != nil {
			Identity.err = err
			return
		}
		remote.SetClientSecret(secret)
		remote.SetKeySlotFile(filepath.Join(appdir.Dir(), "desktop-client-key-slot"))
	})
	return Identity.err
}

func RemoteServerLink() string {
	store, err := Load()
	if err != nil {
		return ""
	}
	return store.Current().Link
}

func RemoteServerPath() string { return filepath.Join(appdir.Dir(), "desktop-workspaces.json") }

func SaveRemoteServer(link string) error {
	link = strings.TrimSpace(link)
	if link != "" {
		if _, err := remote.ParseLink(link); err != nil {
			return err
		}
	}
	store, err := Load()
	if err != nil {
		return err
	}
	if link == "" {
		store.Active = Local
	} else {
		item, err := store.Remember(link, "")
		if err != nil {
			return err
		}
		if !item.AgentOnly() {
			store.Active = item.ID
		}
	}
	return store.Save()
}

func Defaults() Store {
	return Store{Version: 1, Active: Local, Items: []Workspace{{ID: Local, Name: "Local"}}}
}

type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Link string `json:"link,omitempty"`
}

func (w Workspace) AgentOnly() bool { return remote.IsAgentOnlyLink(w.Link) }

type Store struct {
	Version int         `json:"version"`
	Active  string      `json:"active"`
	Items   []Workspace `json:"items"`
}

func (s Store) Clone() Store {
	s.Items = append([]Workspace(nil), s.Items...)
	return s
}

func (s Store) Current() Workspace {
	item, _ := s.Find(s.Active)
	return item
}

func (s Store) Find(id string) (Workspace, bool) {
	for _, item := range s.Items {
		if item.ID == id {
			return item, true
		}
	}
	return Workspace{}, false
}

func (s *Store) Remember(link, name string) (Workspace, error) {
	id, err := IDFromLink(link)
	if err != nil {
		return Workspace{}, err
	}
	id = "remote-" + id
	name = strings.TrimSpace(name)
	for i := range s.Items {
		if s.Items[i].ID == id {
			if name != "" {
				s.Items[i].Name = name
			}
			return s.Items[i], nil
		}
	}
	if name == "" {
		if remote.IsAgentOnlyLink(link) {
			name = fmt.Sprintf(locales.T("Agent computer %d"), len(s.Items))
		} else {
			name = fmt.Sprintf("Remote workspace %d", len(s.Items))
		}
	}
	item := Workspace{ID: id, Name: name, Link: strings.TrimSpace(link)}
	s.Items = append(s.Items, item)
	return item, nil
}

func (s Store) Save() error {
	if err := os.MkdirAll(appdir.Dir(), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return fsutil.WritePrivateFile(RemoteServerPath(), data)
}

func Load() (Store, error) {
	store := Defaults()
	data, err := os.ReadFile(RemoteServerPath())
	if err == nil {
		var saved Store
		if json.Unmarshal(data, &saved) != nil || saved.Version != 1 {
			return store, errors.New("Unable to read the workspace list")
		}
		for _, item := range saved.Items {
			if item.ID == Local {
				continue
			}
			remembered, err := store.Remember(item.Link, item.Name)
			if err != nil || remembered.ID != item.ID {
				return Defaults(), errors.New("The saved workspace connection is invalid")
			}
		}
		if item, ok := store.Find(saved.Active); ok && !item.AgentOnly() {
			store.Active = saved.Active
		}
		return store, nil
	}
	if !os.IsNotExist(err) {
		return store, errors.New("Unable to read the workspace list")
	}
	// Migrate the old singleton in memory. The next successful selection
	// saves the registry; an intentional local selection never resurrects it.
	data, err = os.ReadFile(filepath.Join(appdir.Dir(), "remote-client.json"))
	if os.IsNotExist(err) {
		return store, nil
	}
	if err != nil {
		return store, errors.New("Unable to read the previous server connection")
	}
	var legacy struct {
		Link string `json:"link"`
	}
	if json.Unmarshal(data, &legacy) != nil {
		return store, errors.New("The previous server connection is invalid")
	}
	if legacy.Link != "" {
		item, err := store.Remember(legacy.Link, "")
		if err != nil {
			return store, errors.New("The previous server connection is invalid")
		}
		if !item.AgentOnly() {
			store.Active = item.ID
		}
	}
	return store, nil
}

const Local = "local"

func IDFromLink(raw string) (string, error) {
	addr, err := remote.ParseLink(raw)
	if err != nil {
		return "", err
	}
	return CacheName(string(addr)), nil
}

// cacheName names a file or directory without the value it stands for.
func CacheName(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:12])
}
