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

func TestInstallScriptsBackupLifecycleAndResilience(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	probe := `
import importlib.util, json, pathlib, shutil, subprocess, tempfile
from unittest import mock

spec = importlib.util.spec_from_file_location("install_macos", "scripts/install-macos.py")
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

import install_provenance as prov

with tempfile.TemporaryDirectory() as tmp:
    base = pathlib.Path(tmp)
    root = base / "repo"
    apps = base / "Applications"
    (root / "build/darwin-arm64/Miya.app/Contents/MacOS").mkdir(parents=True)
    source = root / "build/darwin-arm64/Miya.app"
    (source / "Contents/MacOS/Miya").write_bytes(b"new-binary")

    target = apps / "Miya.app"
    (target / "Contents/MacOS").mkdir(parents=True)
    (target / "Contents/MacOS/Miya").write_bytes(b"old-binary")

    old_backup = apps / ".Miya-backup-20260101-000000-000000"
    (old_backup / "Contents/MacOS").mkdir(parents=True)
    stale_stage = apps / ".Miya-install-20260101-000000-000000.app"
    stale_stage.mkdir(parents=True)
    current_backup = apps / ".Miya-backup-20261229-000000-000000"
    (current_backup / "Contents/MacOS").mkdir(parents=True)

    # 1) cleanup_stale_installs preserves keep_backup while removing older stale backups/stages
    with mock.patch.object(mod, "lsregister_unregister", return_value=False), \
         mock.patch.object(mod, "lsregister_register", return_value=None), \
         mock.patch.object(mod, "stale_lsregister_paths", return_value=[]):
        res_keep = mod.cleanup_stale_installs(root, source, target, keep_build=True, keep_backup=current_backup)
        assert current_backup.exists(), "current_backup must be preserved when keep_backup is set"
        assert not old_backup.exists(), "older backup must be cleaned up"
        assert not stale_stage.exists(), "stale install stage must be cleaned up"
        assert str(current_backup) not in res_keep["removed_backups"]
        assert str(old_backup) in res_keep["removed_backups"]

        res_drop = mod.cleanup_stale_installs(root, source, target, keep_build=True, keep_backup=None)
        assert not current_backup.exists(), "current_backup should be removed once keep_backup is None"
        assert str(current_backup) in res_drop["removed_backups"]

    # 2) atomic_install cleans up stage on stage codesign failure
    def fake_ditto(cmd, check=False):
        shutil.copytree(cmd[1], cmd[2])
        return subprocess.CompletedProcess(cmd, 0)

    with mock.patch.object(mod.subprocess, "run", side_effect=fake_ditto), \
         mock.patch.object(mod, "verify_codesign", side_effect=subprocess.CalledProcessError(1, "codesign")):
        try:
            mod.atomic_install(source, target)
            raise AssertionError("expected codesign failure")
        except subprocess.CalledProcessError:
            pass
        assert list(apps.glob(".Miya-install-*.app")) == [], "stage must be cleaned up when stage codesign fails"
        assert (target / "Contents/MacOS/Miya").read_bytes() == b"old-binary"

    # 3) atomic_install restores backup when post-swap verify_codesign(target) fails
    calls = {"n": 0}
    def fail_second_codesign(app):
        calls["n"] += 1
        if calls["n"] == 2:
            raise subprocess.CalledProcessError(1, "codesign")

    with mock.patch.object(mod.subprocess, "run", side_effect=fake_ditto), \
         mock.patch.object(mod, "verify_codesign", side_effect=fail_second_codesign):
        try:
            mod.atomic_install(source, target)
            raise AssertionError("expected target codesign failure")
        except subprocess.CalledProcessError:
            pass
        assert (target / "Contents/MacOS/Miya").read_bytes() == b"old-binary", "backup must be restored on post-swap codesign failure"
        assert list(apps.glob(".Miya-backup-*")) == [], "backup was restored back to target"
        assert list(apps.glob(".Miya-failed-*.app")) == [], "failed target copy must be removed"

    # 4) wait_for_service_upgrade settles outdated_idle -> upgraded
    statuses = iter([
        {
            "socket_exists": True,
            "installed_binary": str(target / "Contents/MacOS/Miya"),
            "installed_binary_mtime_unix": 1700000900,
            "hello": {"pid": 10, "exe": str(target / "Contents/MacOS/Miya"), "exeTime": "2023-11-14T22:13:20Z", "busy": False},
            "state": {"busy_projects": {}},
        },
        {
            "socket_exists": True,
            "installed_binary": str(target / "Contents/MacOS/Miya"),
            "installed_binary_mtime_unix": 1700000000,
            "hello": {"pid": 12, "exe": str(target / "Contents/MacOS/Miya"), "exeTime": "2023-11-14T22:13:20Z", "busy": False},
            "state": {"busy_projects": {}},
        },
    ])
    with mock.patch.object(mod, "query_service_status", side_effect=lambda *_: next(statuses)):
        _, summary = mod.wait_for_service_upgrade(root / "scripts/service-status.py", target, timeout=1.0, interval=0.01)
        assert summary["status"] == "upgraded" and summary["pid"] == 12, f"unexpected settle summary: {summary}"

    # 5) stale_lsregister_paths scopes build/ check to repo_root/build only
    other_checkout_app = base / "other-checkout/build/darwin-arm64/Miya.app"
    other_checkout_app.mkdir(parents=True)
    dump = "\n".join([
        f"path: {source} (0x1)",
        f"path: {other_checkout_app} (0x2)",
        f"path: {target} (0x3)",
    ])
    fake_lsreg = base / "fake-lsregister"
    fake_lsreg.write_text("#!/bin/sh\n")
    with mock.patch.object(mod, "LSREGISTER", fake_lsreg), \
         mock.patch.object(mod.subprocess, "run", return_value=subprocess.CompletedProcess(["lsregister"], 0, stdout=dump, stderr="")):
        stale = mod.stale_lsregister_paths(target, root=root)
        assert str(source) in stale, f"repo build app should be flagged stale: {stale}"
        assert str(other_checkout_app) not in stale, f"unrelated checkout build app must NOT be flagged stale: {stale}"

    # 6) install_provenance offline handling
    with mock.patch.object(prov, "git", return_value=b"origin\n"):
        assert prov.fetch_origin(root, offline=True) == "skipped_offline"
        with mock.patch.object(prov.subprocess, "run", side_effect=subprocess.CalledProcessError(128, "git", stderr="fatal: Could not resolve host")):
            assert prov.fetch_origin(root, allow_offline=True) == "fallback_offline"
            try:
                prov.fetch_origin(root)
                raise AssertionError("expected SystemExit on fetch failure without offline flags")
            except SystemExit as exc:
                assert "--offline" in str(exc) and "--allow-offline" in str(exc)

print("OK")
`
	cmd := exec.Command(py, "-c", probe)
	cmd.Env = append(os.Environ(), "PYTHONPATH=scripts")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("install scripts resilience probe failed: %v\n%s", err, out)
	}
	text := strings.TrimSpace(string(out))
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[len(lines)-1]) != "OK" {
		t.Fatalf("unexpected probe output: %s", out)
	}
	if !strings.Contains(text, "WARNING: --offline set") || !strings.Contains(text, "continuing offline") {
		t.Fatalf("expected offline warnings in probe output: %s", out)
	}
}
