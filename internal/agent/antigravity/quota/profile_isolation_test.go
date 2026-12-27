package quota

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/agent/quota"
)

func TestUsageWithExplicitDefaultDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(filepath.Join(dir, "antigravity-cli"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	binary := fakeAgy(t, usageReply(geminiGroup))
	target := quota.Target{
		Agent: catalog.Antigravity, Legacy: true, Home: dir,
		Env: []string{"ANTIGRAVITY_GEMINI_DIR=" + dir},
	}
	r, err := (Provider{Binary: binary}).ReadProfile(t.Context(), target, false)
	if err != nil || !r.SignedIn || len(r.Windows) != 2 {
		t.Fatalf("default profile reading = %+v, err = %v", r, err)
	}
}

func TestSignedInWithEnvIsolatesDirectoriesAndBlocksKeychainFallback(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()

	// Seed an OAuth token file only in dirA.
	tokenA := filepath.Join(dirA, "antigravity-cli", "antigravity-oauth-token")
	if err := os.MkdirAll(filepath.Dir(tokenA), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenA, []byte("fake-oauth-token-a"), 0o600); err != nil {
		t.Fatal(err)
	}

	envA := []string{
		"ANTIGRAVITY_GEMINI_DIR=" + dirA,
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
	}
	envB := []string{
		"ANTIGRAVITY_GEMINI_DIR=" + dirB,
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
	}

	if !SignedInWithEnv(context.Background(), "/bin/true", envA) {
		t.Fatalf("expected dirA with token file to report signed in")
	}
	if SignedInWithEnv(context.Background(), "/bin/true", envB) {
		t.Fatalf("expected dirB without token file and with AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 to report signed out (must not fall back to system keychain)")
	}
}

func TestProviderReadWithEnvIsolatesUsageAndAccountEmail(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI requires unix")
	}

	dirA := t.TempDir()
	dirB := t.TempDir()

	for _, tc := range []struct {
		dir   string
		email string
	}{
		{dir: dirA, email: "alice@example.com"},
		{dir: dirB, email: "bob@example.com"},
	} {
		tok := filepath.Join(tc.dir, "antigravity-cli", "antigravity-oauth-token")
		if err := os.MkdirAll(filepath.Dir(tok), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tok, []byte("tok-"+tc.email), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	replyA := usageReply(`{"name":"Gemini Models","buckets":[{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.8,"reset_time":"2026-12-09T07:35:23Z"}]}`)
	replyB := usageReply(`{"name":"Gemini Models","buckets":[{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.2,"reset_time":"2026-12-09T07:35:23Z"}]}`)

	fakeBin := filepath.Join(t.TempDir(), "fake-agy")
	script := `#!/bin/sh
if [ "$*" = "login --status" ]; then
  [ "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" = 1 ] || exit 2
  [ "$HOME/.gemini" -ef "$ANTIGRAVITY_GEMINI_DIR" ] || exit 3
  token=$(cat "$HOME/.gemini/antigravity-cli/antigravity-oauth-token")
  printf 'Signed in as %s (Google OAuth).\n' "${token#tok-}"
  exit 0
fi
if [ "$1" = "usage" ]; then
  [ "$#" = 2 ] && [ "$2" = "--json" ] || exit 2
  # agy 1.5.30 usage looks in ~/.gemini regardless of ANTIGRAVITY_GEMINI_DIR.
  [ "$HOME/.gemini" -ef "$ANTIGRAVITY_GEMINI_DIR" ] || exit 3
  if [ "$ANTIGRAVITY_GEMINI_DIR" = "` + dirA + `" ]; then
    cat <<'EOF_A'
` + replyA + `
EOF_A
  elif [ "$ANTIGRAVITY_GEMINI_DIR" = "` + dirB + `" ]; then
    cat <<'EOF_B'
` + replyB + `
EOF_B
  else
    exit 1
  fi
  exit 0
fi
exit 1
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	readA, err := (Provider{
		Binary: fakeBin,
		Env: []string{
			"ANTIGRAVITY_GEMINI_DIR=" + dirA,
			"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
		},
	}).ReadWithAccount(context.Background())
	if err != nil {
		t.Fatalf("Provider A ReadWithAccount: %v", err)
	}
	if !readA.SignedIn || readA.Account != "alice@example.com" {
		t.Fatalf("Provider A unexpected reading: %+v", readA)
	}

	readB, err := (Provider{
		Binary: fakeBin,
		Env: []string{
			"ANTIGRAVITY_GEMINI_DIR=" + dirB,
			"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
		},
	}).ReadWithAccount(context.Background())
	if err != nil {
		t.Fatalf("Provider B ReadWithAccount: %v", err)
	}
	if !readB.SignedIn || readB.Account != "bob@example.com" {
		t.Fatalf("Provider B unexpected reading: %+v", readB)
	}
	if len(readA.Windows) == 0 || len(readB.Windows) == 0 || readA.Windows[0].Used == readB.Windows[0].Used {
		t.Fatalf("expected isolated quota readings for A (%+v) vs B (%+v)", readA.Windows, readB.Windows)
	}
}
