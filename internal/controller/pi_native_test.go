package controller

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/agent/cliupdate"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	threadlist "miya/internal/chat/history"
	projectmodel "miya/internal/project/model"
	svcclient "miya/internal/service/client"
	"miya/internal/uiruntime"
)

func TestLoadPiSessionsDiscoversAcrossSidebarProjectsAndRespectsArchive(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)

	projA := filepath.Join(t.TempDir(), "alpha")
	projB := filepath.Join(t.TempDir(), "beta")
	if err := os.MkdirAll(projA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projB, 0o700); err != nil {
		t.Fatal(err)
	}

	writeSession := func(project, id, prompt string) {
		t.Helper()
		dir := filepath.Join(agentDir, "sessions", "bucket-"+filepath.Base(project))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		data := `{"type":"session","version":3,"id":"` + id + `","timestamp":"2026-12-12T01:00:00.000Z","cwd":"` + project + `"}` + "\n" +
			`{"type":"message","id":"u1","parentId":null,"message":{"role":"user","content":[{"type":"text","text":"` + prompt + `"}],"timestamp":1700000000000}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, "2026-12-12T01-00-00-000Z_"+id+".jsonl"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeSession(projA, "pi-alpha-1", "Inspect alpha sidebar")
	writeSession(projB, "pi-beta-1", "Inspect beta sidebar")

	c := newBareTestController(t, projA)
	c.Projects, c.SetProjects = uiruntime.CreateSignal([]projectmodel.Project{
		{Name: "alpha", Path: projA},
		{Name: "beta", Path: projB},
	})
	c.Active, c.SetActive = uiruntime.CreateSignal(0)
	c.Revision, c.SetRevision = uiruntime.CreateSignal(0)

	c.LoadPiSessionsSync()

	if got := c.Threads(); len(got) != 1 || got[0].Agent != catalog.Pi || got[0].ServerID != "pi-alpha-1" || got[0].Title != "Inspect alpha sidebar" {
		t.Fatalf("active project threads = %+v", got)
	}
	if got := c.ProjectCache[projB]; len(got) != 1 || got[0].Agent != catalog.Pi || got[0].ServerID != "pi-beta-1" || got[0].Title != "Inspect beta sidebar" {
		t.Fatalf("sidebar project B threads = %+v", got)
	}
	cached := threadlist.Load()
	if len(cached[projA]) != 1 || len(cached[projB]) != 1 {
		t.Fatalf("persisted thread cache = %+v", cached)
	}

	// Archiving a Pi thread hides it so subsequent discovery does not resurrect it.
	c.BackendOf(c.Threads()[0]).Archive(c.Threads()[0])
	if len(c.Threads()) != 0 {
		t.Fatalf("expected archived pi thread removed, got %+v", c.Threads())
	}
	c.LoadPiSessionsSync()
	if len(c.Threads()) != 0 {
		t.Fatalf("archived pi thread was resurrected by discovery: %+v", c.Threads())
	}
}

func TestCodexAccountCheckFallsBackWhenDisconnected(t *testing.T) {
	dir := t.TempDir()
	fakeCodex := filepath.Join(dir, "codex")
	script := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":\("[^"]*"\).*/\1/p')
      printf '{"id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"account/read"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":\("[^"]*"\).*/\1/p')
      if [ -f "$CODEX_HOME/logged-in" ]; then
        printf '{"id":%s,"result":{"account":{"type":"chatgpt","email":"dev@example.com","planType":"plus"}}}\n' "$id"
      else
        printf '{"id":%s,"result":{"account":null}}\n' "$id"
      fi
      ;;
  esac
done
`
	if err := os.WriteFile(fakeCodex, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_BINARY", fakeCodex)
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())

	signedOutHome := t.TempDir()
	signedInHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(signedInHome, "logged-in"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	c := &Controller{
		CodexRuntimes: NewCodexRuntimeManager(),
		Profiles: profile.Config{
			Version: 1,
			Profiles: []profile.Profile{
				{ID: "codex-default", Name: "Codex", Agent: catalog.Codex, Enabled: true, Legacy: true, AuthMode: profile.AuthNative, ConfigDir: signedOutHome},
				{ID: "codex-dev1", Name: "dev1", Agent: catalog.Codex, Enabled: true, AuthMode: profile.AuthNative, ConfigDir: signedInHome},
			},
			Defaults: map[string]string{catalog.Codex: "codex-default"},
		},
	}

	// Even with no live app-server connected, the signed-in secondary profile marks Codex available.
	check := c.agentAccountCheck(catalog.Codex)
	if !check(context.Background()) {
		t.Fatal("expected Codex agentAccountCheck=true via disconnected signed-in profile")
	}

	// Disabling the signed-in profile leaves only the signed-out default -> false.
	c.Profiles.Profiles[1].Enabled = false
	check = c.agentAccountCheck(catalog.Codex)
	if check(context.Background()) {
		t.Fatal("expected Codex agentAccountCheck=false when only signed-out profile is enabled")
	}
}

func TestMirrorAgentBinaryFallsBackToReadyCodexWhenUpdatePathEmpty(t *testing.T) {
	c := &Controller{
		WindowState: appmodel.WindowState{
			Remote: svcclient.NewClosedClient(),
		},
		agentUpdates: map[string]cliupdate.Info{
			catalog.Codex: {Checking: true},
		},
	}
	c.Ready, c.SetReady = uiruntime.CreateSignal(true)
	if path, problem := c.AgentInstall(catalog.Codex); path != "codex" || problem != "" {
		t.Fatalf("AgentInstall(codex) = %q, %q; want %q, %q", path, problem, "codex", "")
	}
}
