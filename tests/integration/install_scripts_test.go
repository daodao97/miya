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
	for _, forbidden := range []string{"pkill", "killall", "SIGKILL", "-9", "os.kill", "service.sock", "service.lock"} {
		if strings.Contains(src, forbidden) {
			t.Errorf("scripts/install-macos.py must never force-kill Miya or delete service files (%q found)", forbidden)
		}
	}
}

func TestInstallMacOSScriptReportsVerificationStates(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	probe := `
import importlib.util, json
spec = importlib.util.spec_from_file_location("install_macos", "scripts/install-macos.py")
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)
cases = {
    "upgraded": mod.classify_service_upgrade({
        "socket_exists": True,
        "installed_binary": "/Applications/Miya.app/Contents/MacOS/Miya",
        "installed_binary_mtime_unix": 1700000000,
        "hello": {"pid": 10, "exe": "/Applications/Miya.app/Contents/MacOS/Miya", "exeTime": "2023-11-14T22:13:20Z", "busy": False},
        "state": {"busy_projects": {}},
    }),
    "deferred_busy": mod.classify_service_upgrade({
        "socket_exists": True,
        "installed_binary": "/Applications/Miya.app/Contents/MacOS/Miya",
        "installed_binary_mtime_unix": 1700000900,
        "hello": {"pid": 11, "exe": "/Applications/Miya.app/Contents/MacOS/Miya", "exeTime": "2023-11-14T22:13:20Z", "busy": True},
        "state": {"busy_projects": {"/proj": True}},
    }),
    "not_running": mod.classify_service_upgrade({"socket_exists": False}),
}
print(json.dumps(cases))
`
	cmd := exec.Command(py, "-c", probe)
	cmd.Env = append(os.Environ(), "PYTHONPATH=scripts")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("classify_service_upgrade probe failed: %v\n%s", err, out)
	}
	var got map[string]struct {
		Status   string `json:"status"`
		Deferred bool   `json:"deferred"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if got["upgraded"].Status != "upgraded" || got["upgraded"].Deferred {
		t.Fatalf("upgraded case: %+v", got["upgraded"])
	}
	if got["deferred_busy"].Status != "deferred_busy" || !got["deferred_busy"].Deferred {
		t.Fatalf("deferred_busy case: %+v", got["deferred_busy"])
	}
	if got["not_running"].Status != "not_running" || got["not_running"].Deferred {
		t.Fatalf("not_running case: %+v", got["not_running"])
	}
}

func TestBuildMacOSScriptEnforcesNoCGO(t *testing.T) {
	data, err := os.ReadFile("scripts/build-macos.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "export CGO_ENABLED=0") {
		t.Fatal("scripts/build-macos.sh must enforce CGO_ENABLED=0 for purego macOS builds")
	}
}
