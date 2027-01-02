package mobile

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/remote"
)

func TestMobileDrawerDeepSearchHistoryAndMemory(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	left, right := net.Pipe()
	m.Conn = remote.NewPipeConn(left)
	host := remote.NewPipeConn(right)
	defer host.Close()
	defer m.Conn.Close()

	m.State.Projects = []model.ProjectSnapshot{{
		Name: "miya",
		Path: "/repo/miya",
		Threads: []model.Thread{
			{ID: 42, Agent: appmodel.AgentClaude, ServerID: "s42", Title: "Deploy checklist"},
		},
	}}
	m.Menu = true
	m.DrawerSearch = true
	m.DrawerQuery = "redis timeout"

	m.requestOmnibarSearch("redis timeout")
	host.SetReadDeadline(time.Now().Add(time.Second))
	var req remote.Request
	if err := host.Receive(&req); err != nil {
		t.Fatalf("desktop did not receive search-omnibar request: %v", err)
	}
	if req.Op != "search-omnibar" || req.Text != "redis timeout" {
		t.Fatalf("unexpected remote search request: %+v", req)
	}

	payload, _ := json.Marshal(appmodel.OmnibarSearchResult{
		Query: "redis timeout",
		Threads: []appmodel.OmnibarThreadHit{
			{ThreadID: 42, Snippet: "…fixed redis pool read timeout under load…", Source: "disk"},
		},
		Memories: []appmodel.OmnibarMemoryHit{
			{ID: "mem-9", Scope: "project", Project: "/repo/miya", ProjectName: "miya", Kind: "fact", Content: "Redis timeout is configured to 5s", Snippet: "Redis timeout is configured to 5s"},
		},
	})
	m.ReceiveOmnibarSearch(payload, "")

	tt := ui.NewTester(m.ViewRoot, 390, 844)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("Deploy checklist") || !tt.HasText("Redis timeout is configured to 5s") {
		t.Fatalf("mobile deep search results missing history or memory hit: %q", tt.Texts())
	}
}
