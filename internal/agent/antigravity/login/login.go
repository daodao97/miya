package login

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"miya/internal/agent/antigravity/quota"
	"miya/internal/agent/catalog"
	"miya/internal/agent/cli"
	"miya/internal/agent/login"
	"miya/internal/processenv"
)

type Provider struct {
	Binary string
	Env    []string
}

func (p Provider) binary() (string, error) {
	if strings.TrimSpace(p.Binary) != "" {
		return strings.TrimSpace(p.Binary), nil
	}
	path, err := cli.FindBinary(catalog.For(catalog.Antigravity).Command)
	if err != nil {
		return "", errors.New("Antigravity CLI not found. Install the official CLI first.")
	}
	return path, nil
}

func (p Provider) Check(ctx context.Context) (login.Identity, error) {
	path, err := p.binary()
	if err != nil {
		return login.Identity{}, err
	}
	signedIn := quota.SignedInWithEnv(ctx, path, p.Env)
	var email string
	if signedIn {
		email = quota.ActiveEmailWithEnv(ctx, path, p.Env)
	}
	return login.Identity{LoggedIn: signedIn, Email: email}, ctx.Err()
}

const callbackURL = "https://antigravity.google/oauth-callback"

// Keep the official terminal login process alive so agy owns the OAuth
// verifier, exchanges the code, and saves credentials on this machine.
func (p Provider) Start(ctx context.Context, method string) (login.Flow, login.Challenge, error) {
	path, err := p.binary()
	if err != nil {
		return nil, login.Challenge{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	args := []string{"acp", "--login", "--disable-telemetry"}
	if dir := envValue(p.Env, "ANTIGRAVITY_GEMINI_DIR"); dir != "" {
		if filepath.IsAbs(dir) {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				cancel()
				return nil, login.Challenge{}, errStart
			}
		}
		args = append(args, "--gemini-dir", dir)
	}
	cmd := processenv.CommandContext(ctx, path, args...)
	// Select agy's SSH behavior so it prints a manual link instead of
	// opening a browser on the credential host.
	extra := append([]string(nil), p.Env...)
	extra = append(extra, "SSH_CONNECTION=127.0.0.1 1 127.0.0.1 22")
	cmd.Env = processenv.Environ(path, extra...)
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = time.Second
	cli.IsolateReader(cmd)
	processenv.Prepare(cmd)

	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, login.Challenge{}, errStart
	}
	out, writer := io.Pipe()
	cmd.Stdout, cmd.Stderr = writer, writer
	if err := cmd.Start(); err != nil {
		cancel()
		in.Close()
		out.Close()
		writer.Close()
		return nil, login.Challenge{}, errStart
	}

	f := &flow{in: in, cancel: cancel, done: make(chan struct{})}
	links := make(chan *url.URL, 1)
	go func() {
		f.err = cmd.Wait()
		writer.Close()
		close(f.done)
	}()
	go func() {
		defer out.Close()
		scan := bufio.NewScanner(out)
		for scan.Scan() {
			if link := authorizationLink(strings.TrimSpace(scan.Text())); link != nil {
				links <- link
				break
			}
		}
		// Consume remaining output without retaining or reporting it.
		_, _ = io.Copy(io.Discard, out)
	}()

	timeout := time.NewTimer(45 * time.Second)
	defer timeout.Stop()
	select {
	case link := <-links:
		f.state = link.Query().Get("state")
		return f, login.Challenge{URL: link.String()}, nil
	case <-f.done:
	case <-timeout.C:
	case <-ctx.Done():
	}
	f.Close()
	return nil, login.Challenge{}, errStart
}

var errStart = errors.New("Unable to generate an Antigravity sign-in link. Update the official CLI and try again.")

func envValue(env []string, key string) string {
	prefix := key + "="
	val := ""
	for _, entry := range env {
		if v, ok := strings.CutPrefix(entry, prefix); ok {
			val = strings.TrimSpace(v)
		}
	}
	return val
}

func authorizationLink(line string) *url.URL {
	u, err := url.Parse(line)
	if err != nil || u.Scheme != "https" || u.Host != "accounts.google.com" || u.User != nil {
		return nil
	}
	if u.Path != "/o/oauth2/auth" && u.Path != "/o/oauth2/v2/auth" {
		return nil
	}
	q := u.Query()
	if q.Get("state") == "" || q.Get("code_challenge") == "" || q.Get("redirect_uri") != callbackURL {
		return nil
	}
	return u
}

type flow struct {
	in     io.WriteCloser
	cancel context.CancelFunc
	done   chan struct{}
	state  string
	err    error // published when done closes
}

func (f *flow) Submit(ctx context.Context, code string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.Contains(code, "://") {
		u, err := url.Parse(code)
		if err != nil || u.Scheme != "https" || u.Host != "antigravity.google" || u.User != nil ||
			u.Path != "/oauth-callback" || u.Query().Get("state") != f.state {
			return errors.New("Paste the authorization code or callback URL from this Antigravity sign-in link.")
		}
		code = u.Query().Get("code")
	}
	if code == "" || strings.ContainsAny(code, " \t\r\n\x00\x1b") {
		return errors.New("Paste a single authorization code")
	}
	if _, err := io.WriteString(f.in, code+"\n"); err != nil {
		return errors.New("Antigravity sign-in failed. Generate a new link and try again.")
	}
	return nil
}

func (f *flow) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.done:
		if f.err != nil {
			return errors.New("Antigravity sign-in failed. Generate a new link and try again.")
		}
		return nil
	}
}

func (f *flow) Close() {
	f.cancel()
	_ = f.in.Close()
}
