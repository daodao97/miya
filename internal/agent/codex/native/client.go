// Package codex implements the native Codex app-server LF-delimited protocol.
package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"miya/internal/agent/cli"
	"miya/internal/processenv"
)

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("Codex (%d): %s", e.Code, e.Message) }

type Frame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}
type response struct {
	data json.RawMessage
	err  error
}
type Client struct {
	binary      string
	epoch       string
	cmd         *exec.Cmd
	input       io.WriteCloser
	writeSem    chan struct{}
	mu          sync.Mutex
	pending     map[string]chan response
	next        uint64
	err         error
	done        chan struct{}
	events      chan Frame
	once        sync.Once
	closeOnce   sync.Once
	exited      chan struct{}
	watchers    map[uint64]notificationWatcher
	nextWatcher uint64
}

type notificationWatcher struct {
	method string
	frames chan Frame
}

// WatchNotifications observes a native notification without taking it away
// from the controller's event stream. Register before starting an operation.
func (c *Client) WatchNotifications(method string) (<-chan Frame, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.watchers == nil {
		c.watchers = make(map[uint64]notificationWatcher)
	}
	c.nextWatcher++
	id := c.nextWatcher
	frames := make(chan Frame, 8)
	c.watchers[id] = notificationWatcher{method, frames}
	return frames, func() { c.mu.Lock(); delete(c.watchers, id); c.mu.Unlock() }
}

func Binary() (string, error) {
	if p := os.Getenv("CODEX_BINARY"); p != "" {
		return processenv.AgentBinary(p)
	}
	if p, err := processenv.AgentBinary("codex"); err == nil {
		return preferNewerStandalone(p), nil
	}
	if processenv.AgentWSL() == "" {
		if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
			candidate := filepath.Join(home, ".codex/packages/standalone/current/bin/codex")
			if p, err := exec.LookPath(candidate); err == nil {
				return p, nil
			}
		}
	}
	const appBinary = "/Applications/Codex.app/Contents/Resources/codex"
	if info, err := os.Stat(appBinary); err == nil && !info.IsDir() {
		return appBinary, nil
	}
	return "", errors.New("Codex executable not found; install Codex CLI or set CODEX_BINARY")
}

// A shell PATH can put an older global npm Codex ahead of the standalone
// install found by a desktop launch. Their app-servers can advertise different
// models. Compare package metadata without executing either CLI during lookup.
// Keep PATH precedence for wrappers, unknown layouts and explicit commands.
func preferNewerStandalone(found string) string {
	if !filepath.IsAbs(found) {
		return found
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return found
	}
	local := filepath.Join(home, ".local/bin/codex")
	if found == local {
		return found
	}
	npm, err := filepath.EvalSymlinks(found)
	if err != nil || !strings.HasSuffix(filepath.ToSlash(npm), "/lib/node_modules/@openai/codex/bin/codex.js") {
		return found
	}
	if _, err := exec.LookPath(local); err != nil {
		return found
	}
	root := filepath.Join(home, ".codex/packages/standalone/current")
	standalone, err := filepath.EvalSymlinks(local)
	if err != nil {
		return found
	}
	entry, err := filepath.EvalSymlinks(filepath.Join(root, "bin/codex"))
	if err != nil || entry != standalone {
		return found
	}
	var pkg struct{ Name, Version string }
	data, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(npm)), "package.json"))
	if err != nil || json.Unmarshal(data, &pkg) != nil || pkg.Name != "@openai/codex" || !semver.IsValid("v"+pkg.Version) {
		return found
	}
	var release struct{ Variant, Entrypoint, Version string }
	data, err = os.ReadFile(filepath.Join(root, "codex-package.json"))
	if err != nil || json.Unmarshal(data, &release) != nil || release.Variant != "codex" ||
		release.Entrypoint != "bin/codex" ||
		semver.Compare("v"+release.Version, "v"+pkg.Version) <= 0 {
		return found
	}
	return local
}

// Start runs the app-server for cwd; args follow app-server, such as -c
// config overrides.
func Start(ctx context.Context, binary, cwd string, args ...string) (*Client, error) {
	return StartWithEnv(ctx, binary, cwd, os.Environ(), args...)
}

// StartWithEnv starts an isolated native operation with the CLI's account
// directory and toolchain environment supplied by its caller.
func StartWithEnv(ctx context.Context, binary, cwd string, env []string, args ...string) (*Client, error) {
	if !filepath.IsAbs(cwd) {
		return nil, errors.New("workspace must be an absolute path")
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("workspace is not a directory")
	}
	if binary == "" {
		binary, err = Binary()
		if err != nil {
			return nil, err
		}
	}
	binary, err = processenv.PinWSL(ctx, binary)
	if err != nil {
		return nil, err
	}
	cmd := processenv.Command(binary, append([]string{"app-server", "--listen", "stdio://"}, args...)...)
	cli.IsolateGroup(cmd)
	cmd.Dir = cwd
	// Authentication and provider configuration remain owned by Codex.
	cmd.Env = processenv.WithPath(env, binary)
	if err := ensureCodexHome(cmd.Env); err != nil {
		return nil, err
	}
	stderr := newStderrTail()
	cmd.Stderr = stderr
	// A background command Codex started can hold stderr open after Codex exits.
	cmd.WaitDelay = 2 * time.Second
	processenv.Prepare(cmd)
	input, output, err := cli.StartStdio(cmd)
	if err != nil {
		return nil, err
	}
	c := newClient(input)
	c.cmd = cmd
	c.binary = binary
	c.epoch = fmt.Sprintf("%d:%d", cmd.Process.Pid, time.Now().UnixNano())
	c.exited = make(chan struct{})
	go func() {
		err := c.readFrames(output)
		waited := make(chan error, 1)
		go func() { waited <- cmd.Wait() }()
		var exitErr error
		exited := false
		if err != nil {
			// The stream usually ends because the process is exiting; its status
			// and stderr explain the end better than EOF does.
			select {
			case exitErr = <-waited:
				exited = true
			case <-time.After(time.Second):
			}
			if exitErr != nil {
				err = fmt.Errorf("Codex process exited: %w", exitErr)
			}
			c.fail(withStderr(err, stderr))
		}
		close(c.events)
		c.Close()
		if !exited {
			if exitErr = <-waited; exitErr != nil {
				c.fail(fmt.Errorf("Codex process exited: %w", exitErr))
			}
		}
		close(c.exited)
	}()
	if err = c.Call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "quickgui_chat", "title": "QuickGUI Chat", "version": "0.1.0"}, "capabilities": map[string]any{"experimentalApi": true}}, nil); err != nil {
		c.Close()
		select {
		case <-c.exited:
		case <-time.After(3 * time.Second):
		}
		return nil, withStderr(err, stderr)
	}
	if err = c.write(map[string]any{"method": "initialized"}); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// Codex CLI refuses to start app-server when CODEX_HOME points to a directory
// that does not exist yet (for example, a newly created native profile).
func ensureCodexHome(env []string) error {
	var home string
	for _, entry := range env {
		key, val, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(key, "CODEX_HOME") {
			home = strings.TrimSpace(val)
		}
	}
	if home == "" || !filepath.IsAbs(home) {
		return nil
	}
	return os.MkdirAll(home, 0o700)
}
func newClient(input io.WriteCloser) *Client {
	return &Client{
		input:    input,
		writeSem: make(chan struct{}, 1),
		pending:  make(map[string]chan response),
		done:     make(chan struct{}),
		events:   make(chan Frame, 256),
	}
}
func (c *Client) Events() <-chan Frame  { return c.events }
func (c *Client) Done() <-chan struct{} { return c.done }
func (c *Client) Err() error            { c.mu.Lock(); defer c.mu.Unlock(); return c.err }
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.next++
	id := "quickgui:" + strconv.FormatUint(c.next, 10)
	key := strconv.Quote(id)
	ch := make(chan response, 1)
	c.pending[key] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, key); c.mu.Unlock() }()
	if err := c.writeCtx(ctx, map[string]any{"id": id, "method": method, "params": params}); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%s write: %w", method, err)
		}
		return err
	}

	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if out != nil {
			return json.Unmarshal(r.data, out)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", method, ctx.Err())
	case <-c.done:
		return c.Err()
	}
}
func (c *Client) Reply(id json.RawMessage, result any) error {
	return c.write(map[string]any{"id": id, "result": result})
}
func (c *Client) Reject(id json.RawMessage, message string) error {
	return c.write(map[string]any{"id": id, "error": RPCError{Code: -32601, Message: message}})
}
func (c *Client) acquireWrite(ctx context.Context) error {
	select {
	case c.writeSem <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-c.writeSem
			return err
		}
		select {
		case <-c.done:
			<-c.writeSem
			return c.Err()
		default:
			return nil
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.Err()
	}
}

func (c *Client) write(v any) error {
	return c.writeCtx(context.Background(), v)
}

func (c *Client) writeCtx(ctx context.Context, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = processenv.ProtocolPaths(data, c.binary, true)
	data = append(data, '\n')
	if err := c.acquireWrite(ctx); err != nil {
		return err
	}
	if ctx.Done() == nil {
		defer func() { <-c.writeSem }()
		_, err = c.input.Write(data)
		if err != nil {
			c.fail(err)
		}
		return err
	}
	written := make(chan error, 1)
	go func() {
		defer func() { <-c.writeSem }()
		_, err := c.input.Write(data)
		if err != nil {
			c.fail(err)
		}
		written <- err
	}()
	select {
	case err := <-written:
		return err
	case <-ctx.Done():
		select {
		case err := <-written:
			return err
		default:
		}
		c.Close()
		return ctx.Err()
	case <-c.done:
		return c.Err()
	}
}
func (c *Client) read(r io.Reader) {
	if err := c.readFrames(r); err != nil {
		c.fail(err)
	}
	close(c.events)
	c.Close()
}

// Codex sends an entire thread, including inline images, on one line. Borrow
// the reader's buffer for ordinary frames and keep extra storage local to
// a single large frame so it isn't retained for the life of the connection.
func readFrameLine(r *bufio.Reader) ([]byte, error) {
	var parts [][]byte
	for {
		part, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			parts = append(parts, bytes.Clone(part))
			continue
		}
		if len(parts) == 0 {
			return part, err
		}
		return bytes.Join(append(parts, part), nil), err
	}
}

// readFrames delivers frames until the stream ends and says why it ended; nil
// means the client was closed first. Its caller fails the client before
// closing events, so a consumer that sees events end finds Err set.
func (c *Client) readFrames(r io.Reader) error {
	reader := bufio.NewReaderSize(r, 64<<10)
	var readErr error
	for readErr == nil {
		var line []byte
		line, readErr = readFrameLine(reader)
		if len(line) == 0 {
			break
		}
		var f Frame
		if err := json.Unmarshal(processenv.ProtocolPaths(line, c.binary, false), &f); err != nil {
			return fmt.Errorf("invalid Codex protocol frame: %w", err)
		}
		if f.Method == "" && len(f.ID) > 0 {
			c.mu.Lock()
			ch := c.pending[string(f.ID)]
			delete(c.pending, string(f.ID))
			c.mu.Unlock()
			if ch != nil {
				var err error
				if f.Error != nil {
					err = f.Error
				}
				ch <- response{f.Result, err}
			}
			continue
		}
		if f.Method != "" {
			c.mu.Lock()
			for _, w := range c.watchers {
				if f.Method == w.method {
					select {
					case w.frames <- f:
					default:
					}
				}
			}
			c.mu.Unlock()
			select {
			case c.events <- f:
			case <-c.done:
				return nil
			}
		}
	}
	return fmt.Errorf("Codex connection closed: %w", readErr)
}
func (c *Client) fail(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = err
		c.pending = make(map[string]chan response)
		c.mu.Unlock()
		close(c.done)
	})
}
func (c *Client) Close() {
	c.fail(errors.New("Codex connection closed"))
	c.closeOnce.Do(func() {
		// Closing the pipe also releases a writer blocked by a dead server.
		if c.input != nil {
			_ = c.input.Close()
		}
		if c.cmd != nil {
			go func() {
				select {
				case <-c.exited:
					return
				case <-time.After(2 * time.Second):
				}
				// Ask first, so Codex can flush its rollout and stop its commands.
				cli.InterruptGroup(c.cmd)
				select {
				case <-c.exited:
				case <-time.After(3 * time.Second):
					cli.TerminateGroup(c.cmd)
				}
			}()
		}
	})
}

// CloseAndWait is for owned short-lived processes. Their temporary account
// and working directories must outlive native shutdown and its final writes.
func (c *Client) CloseAndWait(ctx context.Context) error {
	c.Close()
	if c.exited == nil {
		return nil
	}
	select {
	case <-c.exited:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RuntimeEpoch identifies this app-server connection, shared by all its threads.
func (c *Client) RuntimeEpoch() string { return c.epoch }
