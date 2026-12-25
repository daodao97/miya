package controller

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	projectmodel "miya/internal/project/model"
	"miya/internal/remote"
	"miya/internal/uiruntime"
)

func newDesktopVoiceTestController(t *testing.T, claudeReady bool) (*Controller, string, []byte) {
	t.Helper()
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	projectDir := t.TempDir()
	c := &Controller{
		WindowState: appmodel.WindowState{
			Cwd:          projectDir,
			Ctx:          context.Background(),
			ProjectCache: map[string][]model.Thread{},
		},
	}
	if claudeReady {
		c.ClaudeBinary = "/usr/bin/true"
	}
	c.Run = func(f func()) { f() }
	c.Agent, c.SetAgent = uiruntime.CreateSignal(catalog.Claude)
	c.DraftPermission, c.SetDraftPermission = uiruntime.CreateSignal("")
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{{Name: "demo", Path: projectDir}})
	c.Threads, c.SetThreads = uiruntime.CreateSignal([]model.Thread{})
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Draft, c.SetDraft = uiruntime.CreateSignal("")
	c.Model, c.SetModel = uiruntime.CreateSignal("")
	c.Effort, c.SetEffort = uiruntime.CreateSignal("")
	c.PermissionPolicy, c.SetPermissionPolicy = uiruntime.CreateSignal("on-request")
	c.Locale, c.SetLocale = uiruntime.CreateSignal("en")
	c.Attachments, c.SetAttachments = uiruntime.CreateSignal([]string{})
	c.Status, c.SetStatus = uiruntime.CreateSignal("")
	c.Ready, c.SetReady = uiruntime.CreateSignal(true)
	c.Approvals, c.SetApprovals = uiruntime.CreateSignal([]interaction.Request{})
	c.HistoryStatus, c.SetHistoryStatus = uiruntime.CreateSignal("")
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)

	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	srv := &control.Server{
		Native: control.Native{
			Capture: func() ([]byte, error) { return pngBytes, nil },
		},
		OnRevoke: func(token string) {
			c.CleanupDesktopVoice(token)
		},
	}
	c.Desktop = srv
	token, err := srv.Open(context.Background())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	srv.AllowPick(token)
	return c, token, pngBytes
}

func TestDesktopVoiceRequiresControlMCP(t *testing.T) {
	c, token, _ := newDesktopVoiceTestController(t, true)
	c.DesktopVoiceCuaAgents = func() []string { return nil }

	frame := c.handleDesktopVoice(context.Background(), remote.Request{
		Op:           "desktop-voice",
		DesktopToken: token,
		RequestID:    "req-1",
		Text:         "Open Safari",
	})
	if !strings.Contains(frame.Error, "UCU") || !strings.Contains(frame.Error, "Cua Driver") {
		t.Fatalf("expected UCU / Cua Driver guidance error, got %+v", frame)
	}
	if c.desktopVoice != nil {
		t.Fatalf("ephemeral session should not be created without desktop control MCP")
	}
}

func TestDesktopVoicePrefersUCUAndSupportsClaudeUCU(t *testing.T) {
	c, _, _ := newDesktopVoiceTestController(t, true)
	// Claude Code with UCU enabled (no Cua Driver) should be selected cleanly.
	agentID, _, tools, err := c.selectDesktopVoiceAgent(map[string][]string{
		catalog.Claude: {"ucu"},
	})
	if err != nil || agentID != catalog.Claude || !hasDesktopTool(tools, "ucu") {
		t.Fatalf("selectDesktopVoiceAgent(claude+ucu) = (%q, %v, %v)", agentID, tools, err)
	}
	// When default agent has neither, prefer an available agent with UCU.
	c.SetAgent(catalog.Codex)
	agentID, _, tools, err = c.selectDesktopVoiceAgent(map[string][]string{
		catalog.Claude: {"ucu"},
		catalog.Pi:     {"cua-driver"},
	})
	if err != nil || agentID != catalog.Claude || !hasDesktopTool(tools, "ucu") {
		t.Fatalf("expected fallback to available UCU agent, got (%q, %v, %v)", agentID, tools, err)
	}
}

func TestDesktopVoiceEphemeralWorkspaceHiddenAndCleanedUp(t *testing.T) {
	c, token, img := newDesktopVoiceTestController(t, true)
	c.DesktopVoiceCuaAgents = func() []string { return []string{catalog.Claude} }

	// Seed an ephemeral thread and temporary capture to verify isolation,
	// snapshot projection, reply/approval extraction, and full cleanup on revoke.
	ws := DesktopVoiceWorkspace()
	if !c.isInternalWorkspace(ws) {
		t.Fatal("desktop voice workspace must be marked internal")
	}
	imgPath, err := saveDesktopVoiceCapture(img)
	if err != nil {
		t.Fatalf("saveDesktopVoiceCapture: %v", err)
	}
	thread := model.Thread{
		ID:            99,
		ServerID:      "ephemeral-srv-1",
		Agent:         catalog.Claude,
		Busy:          true,
		LiveOperation: "Clicking Safari",
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Open Safari"},
			{ID: 2, Role: "assistant", Content: "Old reply"},
			{ID: 3, Role: "user", Content: "Go to news"},
			{ID: 4, Role: "assistant", Content: "Opened News tab."},
		},
	}
	c.AddThread(ws, thread)
	c.desktopVoice = &desktopVoiceSession{
		token:       token,
		threadID:    thread.ID,
		agent:       catalog.Claude,
		prompt:      "Go to news",
		attachments: []string{imgPath},
		revision:    1,
	}
	approval := interaction.Request{
		ID:         json.RawMessage(`"ap-1"`),
		ThreadID:   thread.ServerID,
		Method:     "mcpServer/elicitation/request",
		ServerName: "cua_repl",
		Message:    `Allow Computer Use to use "Safari"?`,
	}
	c.SetApprovals([]interaction.Request{approval})

	// PhoneSnapshot must NOT expose the ephemeral workspace as a user project.
	snap := c.PhoneSnapshot()
	for _, p := range snap.Projects {
		if p.Path == ws {
			t.Fatalf("ephemeral desktop voice workspace leaked into PhoneSnapshot.Projects: %+v", p)
		}
	}

	// DesktopVoiceSnapshot surfaces running state, latest reply after latest user
	// message, and the matching pending approval.
	vs := c.DesktopVoiceSnapshot(token)
	if !vs.Active || !vs.Running || vs.Status != "Clicking Safari" || vs.Reply != "Opened News tab." {
		t.Fatalf("unexpected voice snapshot: %+v", vs)
	}
	if vs.Approval == nil || string(vs.Approval.ID) != `"ap-1"` {
		t.Fatalf("expected approval on voice snapshot, got %+v", vs.Approval)
	}

	// Revoke dispatches OnRevoke asynchronously. Wait for the entire callback
	// before reading the controller state or checking the capture file.
	cleaned := make(chan struct{})
	onRevoke := c.Desktop.OnRevoke
	c.Desktop.OnRevoke = func(token string) {
		onRevoke(token)
		close(cleaned)
	}
	c.Desktop.Revoke(token)
	select {
	case <-cleaned:
	case <-time.After(time.Second):
		t.Fatal("desktop voice cleanup did not finish after lease revocation")
	}
	if c.desktopVoice != nil || len(c.ProjectCache[ws]) != 0 {
		t.Fatalf("ephemeral desktop voice session not cleaned up: dv=%+v cache=%+v", c.desktopVoice, c.ProjectCache[ws])
	}
	if _, err := os.Stat(imgPath); !os.IsNotExist(err) {
		t.Fatalf("temporary screenshot %q was not deleted: err=%v", imgPath, err)
	}
	if after := c.DesktopVoiceSnapshot(token); after.Active || after.Running {
		t.Fatalf("snapshot after cleanup should be inactive: %+v", after)
	}
}

func TestFormatDesktopVoiceTurnNote(t *testing.T) {
	note := formatDesktopVoiceTurnNote(control.LeaseSnapshot{
		Display: &desktop.Display{Name: "Miya Phone Display", Width: 1170, Height: 2532},
		Virtual: true,
	}, []string{"ucu"})
	if !strings.Contains(note, "virtual display") || !strings.Contains(note, "1170x2532") || !strings.Contains(note, "UCU MCP") || !strings.Contains(note, "request_desktop_control") {
		t.Fatalf("unexpected turn note: %q", note)
	}
	var st phoneproto.DesktopVoiceState
	_ = st
}
