package workspace

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	svcproto "miya/internal/service/protocol"
)

// Bridge exposes only the project tools to one native CLI. Its token stays
// on the agent computer. Disconnecting the paired stream closes the listener.
type Bridge struct {
	URL    string
	Token  string
	server *http.Server
}

func Listen(ctx context.Context, stream svcproto.AgentStream) (*Bridge, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	host := ln.Addr().String()
	b := &Bridge{URL: "http://" + host + "/mcp", Token: rand.Text()}
	b.server = &http.Server{
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != host || r.URL.Path != "/mcp" || r.Header.Get("Origin") != "" || r.Header.Get("Authorization") != "Bearer "+b.Token {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST")
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params struct {
					ProtocolVersion string          `json:"protocolVersion"`
					Name            string          `json:"name"`
					Arguments       json.RawMessage `json:"arguments"`
				} `json:"params"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if len(req.ID) == 0 {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
			switch req.Method {
			case "initialize":
				version := req.Params.ProtocolVersion
				switch version {
				case "2025-03-26", "2025-06-18", "2025-11-25":
				default:
					version = "2025-06-18"
				}
				resp["result"] = map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": struct{}{}}, "serverInfo": map[string]string{"name": "workspace", "version": "1.0.0"}}
			case "ping":
				resp["result"] = struct{}{}
			case "tools/list":
				resp["result"] = map[string]any{"tools": Tools()}
			case "tools/call":
				out, err := Invoke(r.Context(), stream, req.Params.Name, req.Params.Arguments)
				if err != nil {
					out = err.Error()
				}
				resp["result"] = map[string]any{"isError": err != nil, "content": []map[string]string{{"type": "text", "text": out}}}
			default:
				resp["error"] = map[string]any{"code": -32601, "message": "Unsupported MCP method"}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
		}),
	}
	go b.server.Serve(ln)
	return b, nil
}

func (b *Bridge) Close() { _ = b.server.Close() }

// Invoke accepts the same narrow name set for MCP and Codex dynamic calls.
func Invoke(ctx context.Context, stream svcproto.AgentStream, name string, args json.RawMessage) (string, error) {
	if !strings.HasPrefix(name, "workspace_") {
		return "", errors.New("Unknown project tool")
	}
	for _, tool := range Tools() {
		if tool.Name == name {
			if len(args) == 0 {
				args = json.RawMessage("{}")
			}
			return stream.Tool(ctx, name, args)
		}
	}
	return "", errors.New("Unknown project tool")
}
