// Package native connects to Antigravity's ACP v1 subprocess over NDJSON.
package native

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"miya/internal/agent/cli"
	"miya/internal/processenv"
)

type frame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("ACP %d: %s", e.Code, e.Message) }

type Handler func(client *Client, method string, id, params json.RawMessage)

type Client struct {
	out     io.Writer
	writeMu sync.Mutex
	done    chan struct{}
	readErr error // published when done closes
	cancel  context.CancelFunc
	seq     atomic.Uint64
	mu      sync.Mutex
	waiters map[string]chan frame
	pid     int
}

func Start(ctx context.Context, binary, cwd string, handle Handler) (*Client, error) {
	return start(ctx, binary, cwd, handle, nil, nil)
}

func StartWithEnv(ctx context.Context, binary, cwd string, env []string, handle Handler) (*Client, error) {
	return start(ctx, binary, cwd, handle, nil, env)
}

// StartMetadata runs ACP without loading default customizations or starting updates.
func StartMetadata(ctx context.Context, binary, cwd string) (*Client, error) {
	return StartMetadataWithEnv(ctx, binary, cwd, nil)
}

// StartMetadataWithEnv runs metadata-only ACP with explicit profile environment overrides.
func StartMetadataWithEnv(ctx context.Context, binary, cwd string, env []string) (*Client, error) {
	merged := append([]string{"AGY_CLI_DISABLE_AUTO_UPDATE=true"}, env...)
	return start(ctx, binary, cwd, nil,
		[]string{"--disable-telemetry", "--include-default-customizations=false"},
		merged)
}

func start(ctx context.Context, binary, cwd string, handle Handler, args, env []string) (*Client, error) {
	ctx, cancel := context.WithCancel(ctx)
	acpArgs := append([]string{"acp"}, args...)
	if dir := envValue(env, "ANTIGRAVITY_GEMINI_DIR"); dir != "" && !hasArgFlag(acpArgs, "--gemini-dir") {
		acpArgs = append(acpArgs, "--gemini-dir", dir)
	}
	cmd := processenv.CommandContext(ctx, binary, acpArgs...)
	cmd.Dir = cwd
	cmd.Env = processenv.Environ(binary, env...)
	processenv.Prepare(cmd)
	cli.IsolateReader(cmd)
	cmd.WaitDelay = 2 * time.Second
	in, out, err := cli.StartStdio(cmd)
	if err != nil {
		cancel()
		return nil, err
	}
	c := newClient(in)
	c.cancel, c.pid = cancel, cmd.Process.Pid
	go func() {
		err := c.read(out, handle)
		// EOF or invalid NDJSON can leave a child holding stdin open.
		cancel()
		c.readErr = err
		close(c.done)
		_ = cmd.Wait()
	}()
	return c, nil
}

func newClient(out io.Writer) *Client {
	return &Client{out: out, waiters: map[string]chan frame{}, done: make(chan struct{})}
}

func envValue(env []string, key string) string {
	prefix := key + "="
	val := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, prefix); ok {
			val = v
		}
	}
	return strings.TrimSpace(val)
}

func hasArgFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

func (c *Client) PID() int { return c.pid }
func (c *Client) Stop()    { c.cancel() }
func (c *Client) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *Client) read(in io.Reader, handle Handler) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), 64<<20)
	for scanner.Scan() {
		var f frame
		if err := json.Unmarshal(scanner.Bytes(), &f); err != nil {
			return fmt.Errorf("invalid ACP frame: %w", err)
		}
		if f.Method != "" {
			if handle != nil {
				handle(c, f.Method, f.ID, f.Params)
			} else if len(f.ID) > 0 {
				_ = c.Reject(f.ID, -32601, "Unsupported client method")
			}
			continue
		}
		c.mu.Lock()
		if waiter := c.waiters[string(f.ID)]; waiter != nil {
			delete(c.waiters, string(f.ID))
			waiter <- f
		}
		c.mu.Unlock()
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func (c *Client) write(f frame) error {
	f.JSONRPC = "2.0"
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.out.Write(data)
	return err
}

func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	return c.call(ctx, method, params, result, nil)
}

func (c *Client) call(ctx context.Context, method string, params, result any, sent func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	id := fmt.Sprint(c.seq.Add(1))
	waiter := make(chan frame, 1)
	c.mu.Lock()
	c.waiters[id] = waiter
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.waiters, id)
		c.mu.Unlock()
	}()
	if err := c.write(frame{ID: json.RawMessage(id), Method: method, Params: data}); err != nil {
		return err
	}
	if sent != nil {
		sent()
	}
	select {
	case <-c.done:
		// A final response can arrive immediately before the process exits.
		select {
		case f := <-waiter:
			return decodeResult(f, result)
		default:
			return c.readErr
		}
	case <-ctx.Done():
		return ctx.Err()
	case f := <-waiter:
		return decodeResult(f, result)
	}
}

func decodeResult(f frame, result any) error {
	if f.Error != nil {
		return f.Error
	}
	if len(f.Result) == 0 {
		return errors.New("ACP response has no result")
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(f.Result, result)
}

func (c *Client) Notify(method string, params any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(frame{Method: method, Params: data})
}

func (c *Client) Reply(id json.RawMessage, result any) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return c.write(frame{ID: id, Result: data})
}

func (c *Client) Reject(id json.RawMessage, code int, message string) error {
	return c.write(frame{ID: id, Error: &RPCError{Code: code, Message: message}})
}
