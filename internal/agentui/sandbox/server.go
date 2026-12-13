// Package sandbox serves one immutable document and explicit assets on a
// private loopback origin. Only the outer frame can reach the event bridge.
package sandbox

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"miya/internal/agentui"
	"miya/internal/textutil"
)

//go:embed host.js
var hostJS string

//go:embed sdk.js
var sdkJS string

type Options struct {
	Theme, Locale, Background, Foreground, Accent string
	Revision                                      uint64
	Event                                         func(agentui.Request) error
	Resize                                        func(int)
}

type Server struct {
	URL               string
	host, base, frame string
	server            *http.Server
	opts              Options
	doc               agentui.Document
	mu                sync.Mutex
	revision          uint64
	update            []byte
	changed           chan struct{}
}

func Start(doc agentui.Document, opts Options) (*Server, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{host: l.Addr().String(), base: "/" + textutil.NewID() + "/", frame: "/" + textutil.NewID() + "/", opts: opts, doc: doc, changed: make(chan struct{}), revision: opts.Revision}
	s.URL = "http://" + s.host + s.base
	s.server = &http.Server{Handler: s, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8192}
	go s.server.Serve(l)
	return s, nil
}

// FrameURL is the only subframe navigation the native host should allow.
func (s *Server) FrameURL() string { return "http://" + s.host + s.frame + "index.html" }

func (s *Server) Close() { _ = s.server.Close() }

func (s *Server) Push(revision uint64, data json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if revision <= s.revision {
		return
	}
	payload, err := json.Marshal(map[string]any{"kind": "update", "revision": revision, "data": data})
	if err != nil {
		return
	}
	s.update = payload
	s.revision = revision
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-DNS-Prefetch-Control", "off")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), display-capture=(), clipboard-read=(), clipboard-write=(), payment=(), usb=()")
	origin := "http://" + s.host
	if r.Host != s.host {
		http.NotFound(w, r)
		return
	}
	p := r.URL.Path
	if p == s.base+"event" && r.Method == "POST" && r.Header.Get("Origin") == origin && r.Header.Get("X-Miya-UI") == "1" {
		s.event(w, r)
		return
	}
	if r.Method != "GET" {
		http.NotFound(w, r)
		return
	}
	switch {
	case p == s.base:
		nonce := textutil.NewID()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+nonce+"'; frame-src "+s.FrameURL()+"; connect-src 'self'")
		fmt.Fprintf(w, `<!doctype html><meta name="viewport" content="width=device-width, initial-scale=1"><style>body{margin:0}iframe{border:0;width:100vw;height:100vh;display:block}</style><iframe sandbox="allow-scripts" src="%sindex.html"></iframe><script nonce="%s">%s</script>`, s.frame, nonce, hostJS)
	case p == s.base+"updates":
		s.stream(w, r)
	case p == s.frame+"index.html":
		h.Set("Content-Type", "text/html; charset=utf-8")
		assets := origin + s.frame
		h.Set("Content-Security-Policy", "sandbox allow-scripts; script-src 'unsafe-inline' "+assets+"; default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors "+origin+"; style-src 'unsafe-inline' "+assets+"; img-src data: blob: "+assets+"; font-src data: "+assets+"; media-src data: blob:; connect-src 'none'; worker-src 'none'; frame-src 'none'; object-src 'none'")
		s.page(w)
	case strings.HasPrefix(p, s.frame):
		name := strings.TrimPrefix(p, s.frame)
		b, ok := s.doc.Assets[name]
		if !ok || agentui.AssetType(name) == "" {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", agentui.AssetType(name))
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		h.Set("Access-Control-Allow-Origin", "null")
		w.Write(b)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) page(w io.Writer) {
	o := s.opts
	html := strings.TrimSpace(strings.TrimPrefix(s.doc.HTML, "\ufeff"))
	// Provide the SDK before the first author script, including HTML fragments.
	if len(html) > 9 && strings.EqualFold(html[:9], "<!doctype") {
		if i := strings.IndexByte(html, '>'); i >= 0 {
			html = html[i+1:]
		}
	}
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>:root{color-scheme:%s;--miya-bg:%s;--miya-fg:%s;--miya-accent:%s;background:var(--miya-bg);color:var(--miya-fg);accent-color:var(--miya-accent);font:14px system-ui}</style>`, o.Theme, o.Background, o.Foreground, o.Accent)
	initial, _ := json.Marshal(map[string]any{"theme": o.Theme, "locale": o.Locale, "revision": o.Revision, "data": s.doc.Data})
	fmt.Fprintf(w, "<script>%s(%s)</script>", sdkJS, initial)
	io.WriteString(w, html)
}

func (s *Server) event(w http.ResponseWriter, r *http.Request) {
	var q agentui.Request
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 70<<10))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || q.ID != "" || q.Version != 0 || len(q.Data) > agentui.MaxData {
		w.WriteHeader(400)
		return
	}
	switch q.Action {
	case "resize":
		var height int
		if json.Unmarshal(q.Data, &height) != nil || height <= 0 {
			w.WriteHeader(400)
			return
		}
		if s.opts.Resize != nil {
			// The inline renderer caps the requested height to its current viewport.
			s.opts.Resize(height)
		}
	case "submit", "emit", "close":
		if s.opts.Event == nil || s.opts.Event(q) != nil {
			w.WriteHeader(409)
			return
		}
	default:
		w.WriteHeader(400)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	f, ok := w.(http.Flusher)
	if !ok {
		return
	}
	f.Flush()
	for {
		s.mu.Lock()
		data, changed := s.update, s.changed
		s.mu.Unlock()
		if data != nil {
			var b bytes.Buffer
			json.Compact(&b, data)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b.Bytes()); err != nil {
				return
			}
			f.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		}
	}
}
