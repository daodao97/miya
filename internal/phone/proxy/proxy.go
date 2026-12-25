package proxy

import (
	"context"
	"crypto/rand"
	cryptoSubtle "crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

type PhoneFileProxy struct {
	closeOnce   sync.Once
	server      *http.Server
	transport   *http.Transport
	conn        atomic.Pointer[remote.Conn]
	connections sync.Map // Includes hijacked WebSocket connections until Close.
	URL         string
	WebHost     string
	webToken    string
	localRoot     *os.Root
	preview       atomic.Pointer[filePreview]
	mobilePreview bool
	singleFile    bool
}

type filePreview struct{ path, text string }

// NewLocalFileProxy exposes only the selected workspace, including assets
// referenced by HTML previews. os.Root keeps symlinks inside that workspace.
func NewLocalFileProxy(project string) (*PhoneFileProxy, error) {
	root, err := os.OpenRoot(project)
	if err != nil {
		return nil, err
	}
	p := &PhoneFileProxy{localRoot: root}
	if err := p.startHandler("", func(string, string) http.Handler { return http.FileServerFS(root.FS()) }); err != nil {
		root.Close()
		return nil, err
	}
	return p, nil
}

// SetPreview serves an editor snapshot at its original URL without saving it.
// Other requests keep loading the workspace's styles, scripts and images.
func (p *PhoneFileProxy) SetPreview(rel, text string) {
	p.preview.Store(&filePreview{path: "/" + strings.TrimPrefix(rel, "/"), text: text})
}

// The browser sees ordinary same-origin HTTP, including absolute /assets URLs.
// Only the selected project is reachable on this loopback-only origin.
func NewPhoneFileProxy(conn *remote.Conn, project string) (*PhoneFileProxy, error) {
	p := new(PhoneFileProxy)
	p.conn.Store(conn)
	err := p.Start(project, p.dialFiles)
	return p, err
}

// NewRemoteFileProxy gives the viewer access to one desktop file. The browser
// cannot change the desktop path or pass through its own authorization.
func NewRemoteFileProxy(conn *remote.Conn, desktopPath string) (*PhoneFileProxy, error) {
	p := &PhoneFileProxy{singleFile: true}
	p.conn.Store(conn)
	target := "/" + desktopPath[strings.LastIndexAny(desktopPath, "/\\")+1:]
	err := p.startHandler("", func(origin, cookieName string) http.Handler {
		upstream := p.reverseProxy("", "", origin, cookieName, p.dialFiles)
		direct := upstream.Director
		upstream.Director = func(r *http.Request) {
			download := r.URL.Query().Get("download")
			direct(r)
			query := url.Values{"path": {desktopPath}}
			if download == "1" {
				query.Set("download", download)
			}
			r.URL.Path, r.URL.RawPath, r.URL.RawQuery = remote.RemoteFileEndpoint, "", query.Encode()
			if current := p.conn.Load(); current != nil {
				current.AuthorizeRemoteFile(r)
			}
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != target {
				http.NotFound(w, r)
				return
			}
			upstream.ServeHTTP(w, r)
		})
	})
	if err == nil {
		query := url.Values{"path": {(&url.URL{Path: target}).EscapedPath()}, "single": {"1"}}
		p.URL += "?" + query.Encode()
	}
	return p, err
}

func (p *PhoneFileProxy) dialFiles(ctx context.Context) (net.Conn, error) {
	current := p.conn.Load()
	if current == nil {
		return nil, errors.New("Desktop connection lost")
	}
	return current.DialFiles(ctx)
}

func (p *PhoneFileProxy) Start(project string, dial func(context.Context) (net.Conn, error)) error {
	return p.StartProxy("/"+phoneproto.ProjectFileID(project), "", dial)
}

func (p *PhoneFileProxy) StartProxy(prefix, webOrigin string, dial func(context.Context) (net.Conn, error)) error {
	return p.startHandler(webOrigin, func(origin, cookieName string) http.Handler {
		return p.reverseProxy(prefix, webOrigin, origin, cookieName, dial)
	})
}

func (p *PhoneFileProxy) reverseProxy(prefix, webOrigin, origin, cookieName string, dial func(context.Context) (net.Conn, error)) *httputil.ReverseProxy {
	p.transport = &http.Transport{MaxIdleConns: 8, MaxIdleConnsPerHost: 6, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 20 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			return dial(ctx)
		},
	}
	return &httputil.ReverseProxy{Transport: p.transport, ModifyResponse: func(response *http.Response) error {
		location := response.Header.Get("Location")
		if strings.HasPrefix(location, prefix+"/") {
			response.Header.Set("Location", strings.TrimPrefix(location, prefix))
		}
		if webOrigin != "" && response.Header.Get("Access-Control-Allow-Origin") == webOrigin {
			response.Header.Set("Access-Control-Allow-Origin", origin)
		}
		return nil
	}, Director: func(r *http.Request) {
		r.URL.Scheme = "http"
		r.URL.Host = "desktop"
		r.Host = "desktop"
		r.URL.RawPath = prefix + r.URL.EscapedPath()
		r.URL.Path = prefix + r.URL.Path
		if webOrigin == "" {
			r.Header.Del("Cookie")
			r.Header.Del("Authorization")
		} else {
			r.Header.Set("X-Miya-Web-Host", p.WebHost)
			r.Header.Set("X-Miya-Runtime", p.webToken)
			cookies := r.Cookies()
			r.Header.Del("Cookie")
			for _, cookie := range cookies {
				if cookie.Name != cookieName {
					r.AddCookie(cookie)
				}
			}
			if r.Header.Get("Origin") == origin {
				r.Header.Set("Origin", webOrigin)
			}
			if ref := r.Header.Get("Referer"); strings.HasPrefix(ref, origin+"/") {
				r.Header.Set("Referer", webOrigin+strings.TrimPrefix(ref, origin))
			}
		}
	}, ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, "Unable to connect to the desktop service. Check that your desktop is online and the service is running.", http.StatusBadGateway)
	}}
}

func (p *PhoneFileProxy) startHandler(webOrigin string, handler func(origin, cookieName string) http.Handler) error {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(secret[:])
	cookieName := "miya_files_" + token[:12]
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	origin := "http://" + ln.Addr().String()
	bootstrapPath := "/.miya-open/" + token
	if webOrigin != "" {
		bootstrapPath = "/.miya-web-open/" + token
	}
	p.URL = origin + bootstrapPath
	serve := handler(origin, cookieName)
	p.server = &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, ConnState: func(conn net.Conn, state http.ConnState) {
		if state == http.StateNew {
			p.connections.Store(conn, true)
		}
		if state == http.StateClosed {
			p.connections.Delete(conn)
		}
	}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != ln.Addr().String() {
			http.Error(w, "Forbidden", 403)
			return
		}
		if webOrigin == "" && r.Method != "GET" && r.Method != "HEAD" {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if r.URL.Path == bootstrapPath {
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			target := "/"
			if requested := r.URL.Query().Get("path"); strings.HasPrefix(requested, "/") && !strings.HasPrefix(requested, "//") && !strings.ContainsAny(requested, "\\\x00\r\n") {
				if u, err := url.Parse(requested); err == nil && u.Scheme == "" && u.Host == "" && !strings.ContainsAny(u.Path, "\\\x00\r\n") && !strings.HasPrefix(u.Path, "//") {
					target = requested
				}
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		cookie, err := r.Cookie(cookieName)
		if err != nil || cryptoSubtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 {
			http.Error(w, "Forbidden", 403)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != origin {
			http.Error(w, "Forbidden", 403)
			return
		}
		if preview := p.preview.Load(); preview != nil && r.URL.Path == preview.path {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			http.ServeContent(w, r, "preview.html", time.Time{}, strings.NewReader(preview.text))
			return
		}
		p.serveWithMobilePreview(w, r, serve)
	})}
	go p.server.Serve(ln)
	return nil
}

func (p *PhoneFileProxy) SetConn(conn *remote.Conn) {
	p.conn.Store(conn)
	if p.transport != nil {
		p.transport.CloseIdleConnections()
	}
}

func (p *PhoneFileProxy) Close() {
	p.closeOnce.Do(func() {
		p.conn.Store(nil)
		p.server.Close()
		p.connections.Range(func(key, _ any) bool { key.(net.Conn).Close(); p.connections.Delete(key); return true })
		if p.transport != nil {
			p.transport.CloseIdleConnections()
		}
		if p.localRoot != nil {
			p.localRoot.Close()
		}
	})
}
