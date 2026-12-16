package quota

import (
	"context"
	"net/mail"
	"os"
	"os/exec"
	"strings"
	"time"

	"miya/internal/agent/antigravity/native"
	"miya/internal/processenv"
)

func subscriptionAccountWithEnv(ctx context.Context, binary string, env []string) (email, plan string) {
	// Leave time for the already completed quota read to return even if
	// account metadata times out.
	deadline := time.Now().Add(5 * time.Second)
	if parent, ok := ctx.Deadline(); ok && parent.Add(-250*time.Millisecond).Before(deadline) {
		deadline = parent.Add(-250 * time.Millisecond)
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if ctx.Err() != nil {
		return "", ""
	}
	signedIn, email := readLoginStatus(ctx, binary, env)
	if !signedIn || ctx.Err() != nil {
		return "", ""
	}
	return email, subscriptionTierWithEnv(ctx, binary, env)
}

// LoginStatusWithEnv keeps the no-CLI fast path for profiles without credentials.
func LoginStatusWithEnv(ctx context.Context, binary string, env []string) (signedIn bool, email string) {
	if !SignedInWithEnv(ctx, binary, env) {
		return false, ""
	}
	return readLoginStatus(ctx, binary, env)
}

// Call only after finding credentials or reading usage. Gemini CLI's
// google_accounts.json can belong to a different account than agy's OAuth token.
func readLoginStatus(ctx context.Context, binary string, env []string) (signedIn bool, email string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	env = append([]string{"AGY_CLI_DISABLE_AUTO_UPDATE=true"}, env...)
	out, err := profileOutput(ctx, binary, env, "login", "--status")
	if err != nil {
		// agy login --status specifies exit 1 for signed out. Older builds
		// may reject the flag itself with the same exit code.
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 &&
			!strings.Contains(string(exit.Stderr), "unknown flag: --status") {
			return false, ""
		}
		// A timeout or an older CLI without --status cannot confirm an
		// address. Keep the local sign-in indication without guessing one.
		return true, ""
	}
	for line := range strings.Lines(string(out)) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Signed in as "); ok {
			email, _, _ := strings.Cut(rest, " ")
			if addr, err := mail.ParseAddress(email); err == nil && addr.Address == email {
				return true, email
			}
		}
	}
	return true, ""
}

// agy usage reports buckets only. ACP exposes the subscription tier on the
// session response. Close the empty session before stopping the subprocess so
// it does not show up as a conversation.
func subscriptionTierWithEnv(ctx context.Context, binary string, env []string) string {
	dir, err := os.MkdirTemp("", "miya-agy-subscription-")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(dir)
	c, err := native.StartMetadataWithEnv(ctx, binary, dir, env)
	if err != nil {
		return ""
	}
	defer c.Stop()
	caps, err := c.Initialize(ctx)
	if err != nil || !caps.Meta.Antigravity.Tier || caps.Session["close"] == nil {
		return ""
	}
	cwd := dir
	if processenv.IsWSL(binary) {
		cwd = processenv.WSLProjectPath(dir)
	}
	var s native.Session
	if err := c.Call(ctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}}, &s); err != nil {
		return ""
	}
	if s.ID != "" {
		_ = c.Call(ctx, "session/close", map[string]string{"sessionId": s.ID}, nil)
	}
	return strings.TrimSpace(s.Meta.Antigravity.Tier.Name)
}
