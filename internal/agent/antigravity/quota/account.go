package quota

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	"miya/internal/agent/antigravity/native"
	"miya/internal/processenv"
)

func subscriptionAccount(ctx context.Context, binary string) (email, plan string) {
	return subscriptionAccountWithEnv(ctx, binary, nil)
}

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
	email = activeEmailWithEnv(ctx, binary, env)
	return email, subscriptionTierWithEnv(ctx, binary, env)
}

func activeEmail(ctx context.Context, binary string) string {
	return activeEmailWithEnv(ctx, binary, nil)
}

// ActiveEmailWithEnv returns the active Antigravity account email from
// google_accounts.json under the profile's gemini directory.
func ActiveEmailWithEnv(ctx context.Context, binary string, env []string) string {
	return activeEmailWithEnv(ctx, binary, env)
}

func activeEmailWithEnv(ctx context.Context, binary string, env []string) string {
	const limit = 128 << 10
	var source io.Reader
	if target, ok := processenv.WSL(binary); ok {
		// The Windows host can have a different Google account.
		const read = `head -c 131072 -- "${ANTIGRAVITY_GEMINI_DIR:-$HOME/.gemini}/google_accounts.json"`
		wslBin := processenv.WSLBinary(target.Distribution, "sh")
		cmd := processenv.CommandContext(ctx, wslBin, "-c", read)
		if len(env) > 0 {
			cmd.Env = processenv.Environ(wslBin, env...)
		}
		processenv.Prepare(cmd)
		b, err := cmd.Output()
		if err != nil {
			return ""
		}
		source = bytes.NewReader(b)
	} else {
		dir := profileDirFromEnv(env)
		if dir == "" {
			return ""
		}
		f, err := os.Open(filepath.Join(dir, "google_accounts.json"))
		if err != nil {
			return ""
		}
		defer f.Close()
		source = f
	}
	b, err := io.ReadAll(io.LimitReader(source, limit))
	if err != nil {
		return ""
	}
	var accounts struct {
		Active string `json:"active"`
	}
	if json.Unmarshal(b, &accounts) != nil {
		return ""
	}
	email := strings.TrimSpace(accounts.Active)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return ""
	}
	return email
}

// agy usage reports buckets only. ACP exposes the subscription tier on the
// session response. Close the empty session before stopping the subprocess so
// it does not show up as a conversation.
func subscriptionTier(ctx context.Context, binary string) string {
	return subscriptionTierWithEnv(ctx, binary, nil)
}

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
