package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"miya/internal/remote"
	"miya/internal/testenv"
)

type agentPairingHost struct{ events chan func() }

func (h agentPairingHost) RunOnMain(f func()) { h.events <- f }
func (h agentPairingHost) Dispatch(f func())  { h.events <- f }
func (h agentPairingHost) Invalidate()        {}
func (h agentPairingHost) Serve(context.Context, *remote.Conn) {
	panic("phone service started for agent code")
}
func (h agentPairingHost) Files() http.Handler { panic("file service started for agent code") }

func TestAgentSharingLifecycle(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	testenv.LocalRelay(t)
	host := agentPairingHost{make(chan func(), 16)}
	p := NewPairing(host)
	defer p.Close()
	if p.Status().AgentSharingSupported {
		t.Fatal("offered a code without a restricted handler")
	}
	p.Do("agent-start")
	if LoadEnabled() || LoadAgentsEnabled() {
		t.Fatal("unsupported action opened a grant")
	}
	p.AgentService = func(context.Context, *remote.Conn) {}
	p.SaveLink = func(string) (string, error) { t.Fatal("agent code replaced a server connection file"); return "", nil }
	wait := func() string {
		t.Helper()
		timeout := time.After(15 * time.Second)
		for p.Status().AgentBusy {
			select {
			case fn := <-host.events:
				fn()
			case <-timeout:
				t.Fatal("agent pairing timed out")
			}
		}
		st := p.Status()
		if !st.AgentSharingSupported || !remote.IsAgentOnlyLink(st.AgentLink) || !st.AgentEnabled || !p.SharingAgents() || st.Link != "" || st.Enabled || st.AgentMessage != "" {
			t.Fatalf("unexpected agent status after start, error %q", st.AgentMessage)
		}
		if LoadEnabled() || !LoadAgentsEnabled() {
			t.Fatal("preferences do not match the grant")
		}
		if _, err := os.Stat(filepath.Join(Dir(), "remote", "identity.json")); !os.IsNotExist(err) {
			t.Fatal("agent-only start created a workspace identity")
		}
		return st.AgentLink
	}
	p.Do("agent-start")
	first := wait()
	p.Close()
	if !LoadAgentsEnabled() {
		t.Fatal("quit revoked the saved grant")
	}
	p.Do("agent-start")
	if wait() != first {
		t.Fatal("launch changed the grant")
	}
	p.Do("agent-reset")
	if wait() == first {
		t.Fatal("agent reset retained the old identity")
	}
	if err := persistEnabled(false, true); err != nil {
		t.Fatal(err)
	}
	p.Do("agent-stop")
	if p.SharingAgents() || p.Status().AgentLink != "" || LoadAgentsEnabled() || !LoadEnabled() {
		t.Fatal("stopping an agent changed full sharing or left an active grant")
	}
}

func TestStoppedAgentStartDoesNotReturn(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	testenv.LocalRelay(t)
	host := agentPairingHost{make(chan func(), 16)}
	p := NewPairing(host)
	p.AgentService = func(context.Context, *remote.Conn) {}
	defer p.Close()
	p.Do("agent-start")
	p.Do("agent-stop")
	select {
	case f := <-host.events:
		f()
	case <-time.After(10 * time.Second):
		t.Fatal("background start did not return")
	}
	if p.SharingAgents() || p.Status().AgentLink != "" || LoadAgentsEnabled() {
		t.Fatal("a canceled start re-enabled agent sharing")
	}
}
