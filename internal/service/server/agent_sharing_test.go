package server

import (
	"context"
	"testing"
	"time"

	"miya/internal/async"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/remote"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/service/workspaces"
	"miya/internal/testenv"
)

// Both grants run on the same service and a local relay. No real credentials,
// device registry, external relay or model are used.
func TestScopedPairing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MIYA_ISOLATED_DIR", dir)
	testenv.LocalRelay(t)
	ex := async.NewExecutor()
	s := New(agentTestHost{}, ex)
	done := make(chan struct{})
	go func() { ex.Loop(s.Quit); close(done) }()
	defer func() { s.Stop(); <-done }()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	full, err := remote.Start(ctx, remote.Options{StateDir: dir, Service: func(_ context.Context, conn *remote.Conn) { s.HandleConn(&Peer{Wire: conn}) }})
	if err != nil {
		t.Fatal(err)
	}
	defer full.Close()
	start := func() *remote.Bridge {
		t.Helper()
		b, err := remote.StartAgentBridge(ctx, dir, s.HandleAgentConn)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	agents := start()
	defer agents.Close()
	link := agents.Link()
	addr, err := remote.ParseLink(link)
	if err != nil || !remote.IsAgentOnlyLink(link) || remote.IsAgentOnlyLink(full.Link()) || full.Link() == remote.Link(addr) || agents.LANPort() != 0 {
		t.Fatal("grants must use independent identities and listeners")
	}
	if _, _, err := workspaces.ConnectRemoteServiceContext(ctx, link); err == nil {
		t.Fatal("agent code opened a workspace")
	}
	if got := workspaces.CheckComputer(ctx, link); !got.AgentOnly || !got.CatalogOK || got.WorkspaceOK || len(got.Agents) != 1 || got.Agents[0] != "pi" {
		t.Fatalf("agent computer status %+v (context %v)", got, ctx.Err())
	}
	// The authority belongs to the service-side grant, including when a
	// client sends a bare address with no indication of its intended use.
	wire, err := remote.ConnectService(ctx, string(addr))
	if err != nil {
		t.Fatal(err)
	}
	client := svcclient.NewWireClient(wire)
	defer client.Close()
	stop := context.AfterFunc(ctx, client.Close)
	defer stop()
	denyWorkspace := func() {
		t.Helper()
		for _, op := range []string{"hello", "state", "subscribe", "host", "phone", "workspace", "submit",
			svcproto.PairedSubmitOp, svcproto.PanelRegisterOp, svcproto.RemoteWorkRunOp, mcpproto.RemoteWorkOp} {
			if err := client.Call(op, nil, nil); err == nil {
				t.Fatalf("granted %s to agent peer", op)
			}
		}
	}
	denyWorkspace()
	if err := client.Call(svcproto.AgentHelloOp, nil, nil); err != nil {
		t.Fatal(err)
	}
	denyWorkspace()
	var options []svcproto.AgentOption
	if err := client.Call(svcproto.AgentCatalogOp, nil, &options); err != nil || len(options) != 1 {
		t.Fatalf("agent catalog: %v", err)
	}
	if err := client.Call(svcproto.AgentTurnOp, svcproto.AgentTurn{Input: "test"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := workspaces.CheckComputer(ctx, string(addr)); !got.AgentOnly || !got.CatalogOK || got.WorkspaceOK {
		t.Fatalf("untagged status %+v", got)
	}
	agents.Close()
	select {
	case <-client.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("stopping the grant did not disconnect the active agent")
	}
	restored := start()
	if restored.Link() != link {
		restored.Close()
		t.Fatal("agent code changed across restart")
	}
	restored.Close()
	if err := remote.ForgetIdentity(ctx, remote.AgentStateDir(dir)); err != nil {
		t.Fatal(err)
	}
	next := start()
	defer next.Close()
	if next.Link() == link {
		t.Fatal("reset did not revoke the old agent identity")
	}
	if got := workspaces.CheckComputer(ctx, full.Link()); got.AgentOnly || !got.WorkspaceOK || !got.CatalogOK {
		t.Fatalf("full desktop status after agent reset %+v", got)
	}
}
