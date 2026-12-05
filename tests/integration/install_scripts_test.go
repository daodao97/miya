package integration

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServiceStatusScriptReadsHelloAndRedactsState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix socket test")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	// Use a short socket dir under /tmp so macOS AF_UNIX 104-byte path limit is never hit.
	sockDir, err := os.MkdirTemp("", "miya-st-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "s.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			var req struct {
				ID int    `json:"id"`
				Op string `json:"op"`
			}
			_ = json.Unmarshal(scanner.Bytes(), &req)
			var resp map[string]any
			if req.Op == "hello" {
				resp = map[string]any{"id": req.ID, "result": map[string]any{"version": 2, "pid": 4242, "exe": "/Applications/Miya.app/Contents/MacOS/Miya"}}
			} else {
				resp = map[string]any{"id": req.ID, "result": map[string]any{
					"threads":        []map[string]any{{"id": 1, "content": "SECRET_CONVERSATION_TEXT"}},
					"projectThreads": map[string]any{"/proj": []int{1}},
					"projectBusy":    map[string]bool{"/proj": true},
					"drafts":         map[string]string{"1": "SECRET_DRAFT"},
				}}
			}
			data, _ := json.Marshal(resp)
			_, _ = conn.Write(append(data, '\n'))
		}
	}()

	cmd := exec.Command(py, "scripts/service-status.py", "--socket", sockPath, "--app", filepath.Join(sockDir, "missing.app"), "--json")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("service-status.py failed: %v\n%s", err, out)
	}
	text := string(out)
	if strings.Contains(text, "SECRET_CONVERSATION_TEXT") || strings.Contains(text, "SECRET_DRAFT") {
		t.Fatalf("service-status.py leaked conversation/draft content: %s", text)
	}
	var got struct {
		SocketExists bool `json:"socket_exists"`
		Hello        struct {
			PID int `json:"pid"`
		} `json:"hello"`
		State struct {
			CurrentThreads     int             `json:"current_threads"`
			BackgroundProjects int             `json:"background_projects"`
			BusyProjects       map[string]bool `json:"busy_projects"`
		} `json:"state"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, text)
	}
	if !got.SocketExists || got.Hello.PID != 4242 || got.State.CurrentThreads != 1 || got.State.BackgroundProjects != 1 || !got.State.BusyProjects["/proj"] {
		t.Fatalf("unexpected service status: %+v", got)
	}
}

func TestInstallMacOSScriptNeverForceKillsMiya(t *testing.T) {
	data, err := os.ReadFile("scripts/install-macos.py")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	for _, forbidden := range []string{"pkill", "killall", "SIGKILL", "-9"} {
		if strings.Contains(src, forbidden) {
			t.Errorf("scripts/install-macos.py must never force-kill Miya (%q found)", forbidden)
		}
	}
}
