package proxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func startTestMobilePreviewProxy(t *testing.T, singleFile bool, upstreamHandler http.Handler) (*PhoneFileProxy, *http.Client, string) {
	t.Helper()
	upstream := httptest.NewServer(upstreamHandler)
	t.Cleanup(upstream.Close)

	p := &PhoneFileProxy{singleFile: singleFile}
	p.EnableMobilePreview()
	if err := p.StartProxy("", "", func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	resp, err := client.Get(p.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	u, _ := url.Parse(p.URL)
	return p, client, u.Scheme + "://" + u.Host
}

func getDoc(t *testing.T, client *http.Client, target string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Sec-Fetch-Dest", "document")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func TestMobilePreviewMarkdownHTMLSVGJSONAndSource(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><h1>Dir</h1>")
	})
	mux.HandleFunc("/docs/guide.md", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("download") == "1" {
			w.Header().Set("Content-Disposition", `attachment; filename="guide.md"`)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "# Hello Miya\n\n- [x] Done\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n<script>alert(1)</script>\n")
	})
	mux.HandleFunc("/report.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><html><body><h1>Live Report</h1><script>window.ok=1</script></body></html>")
	})
	mux.HandleFunc("/assets/app.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = io.WriteString(w, "console.log('ok');")
	})
	mux.HandleFunc("/diagram.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40"><circle cx="20" cy="20" r="10"/></svg>`)
	})
	mux.HandleFunc("/config.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"miya","count":3}`)
	})
	mux.HandleFunc("/main.go", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "package main\nfunc main() {}\n")
	})

	_, client, origin := startTestMobilePreviewProxy(t, false, mux)

	// 1. Markdown renders as GFM HTML preview with Chinese toggle pill and strict CSP.
	resp, body := getDoc(t, client, origin+"/docs/guide.md", map[string]string{"Accept-Language": "zh-CN"})
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("markdown preview status/type: %d %v", resp.StatusCode, resp.Header)
	}
	for _, want := range []string{"<h1>Hello Miya</h1>", `type="checkbox" checked=""`, "<table>", "&lt;script>", "源码", "/docs/guide.md?miya_view=source"} {
		if !strings.Contains(body, want) {
			t.Fatalf("markdown preview missing %q in %q", want, body)
		}
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("markdown preview did not escape script tag: %q", body)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("markdown preview missing strict CSP: %q", csp)
	}

	// 2. Markdown source mode renders 1-indexed escaped source with Preview toggle.
	resp, body = getDoc(t, client, origin+"/docs/guide.md?miya_view=source", map[string]string{"Accept-Language": "zh-CN"})
	if resp.StatusCode != 200 || !strings.Contains(body, `class="ln">1</td>`) || !strings.Contains(body, "# Hello Miya") || !strings.Contains(body, "预览") || !strings.Contains(body, `href="/docs/guide.md"`) {
		t.Fatalf("markdown source view unexpected: %d %q", resp.StatusCode, body)
	}

	// 3. Markdown download passes through raw attachment untouched.
	resp, body = getDoc(t, client, origin+"/docs/guide.md?download=1", nil)
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") || !strings.HasPrefix(body, "# Hello Miya") {
		t.Fatalf("markdown download altered: %v %q", resp.Header, body)
	}

	// 4. Project HTML preview serves live HTML directly; source mode escapes it.
	resp, body = getDoc(t, client, origin+"/report.html", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "<h1>Live Report</h1><script>window.ok=1</script>") {
		t.Fatalf("html preview altered: %d %q", resp.StatusCode, body)
	}
	resp, body = getDoc(t, client, origin+"/report.html?miya_view=source", map[string]string{"Accept-Language": "en-US"})
	if resp.StatusCode != 200 || !strings.Contains(body, "&lt;h1&gt;Live Report&lt;/h1&gt;") || !strings.Contains(body, "Preview") {
		t.Fatalf("html source view unexpected: %d %q", resp.StatusCode, body)
	}

	// 5. Subresource JS/SVG requests (non-document) are never wrapped.
	req, _ := http.NewRequest(http.MethodGet, origin+"/assets/app.js", nil)
	req.Header.Set("Sec-Fetch-Dest", "script")
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	jsBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(jsBody) != "console.log('ok');" {
		t.Fatalf("js subresource wrapped: %q", jsBody)
	}

	req, _ = http.NewRequest(http.MethodGet, origin+"/diagram.svg", nil)
	req.Header.Set("Sec-Fetch-Dest", "image")
	req.Header.Set("Accept", "image/svg+xml,image/*,*/*")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	svgRaw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/svg+xml") || !strings.Contains(string(svgRaw), "<circle") {
		t.Fatalf("svg image subresource altered: %v %q", resp.Header, svgRaw)
	}

	// 6. SVG document navigation renders responsive preview referencing ?raw=1, and toggles to source.
	resp, body = getDoc(t, client, origin+"/diagram.svg", nil)
	if !strings.Contains(body, `/diagram.svg?raw=1`) || !strings.Contains(body, `/diagram.svg?miya_view=source`) {
		t.Fatalf("svg preview unexpected: %q", body)
	}
	resp, body = getDoc(t, client, origin+"/diagram.svg?miya_view=source", nil)
	if !strings.Contains(body, "&lt;circle") {
		t.Fatalf("svg source unexpected: %q", body)
	}

	// 7. JSON preview pretty-prints; source keeps compact raw JSON.
	resp, body = getDoc(t, client, origin+"/config.json", nil)
	if !strings.Contains(body, `  &#34;name&#34;: &#34;miya&#34;,`) {
		t.Fatalf("json preview not pretty-printed: %q", body)
	}
	resp, body = getDoc(t, client, origin+"/config.json?miya_view=source", nil)
	if !strings.Contains(body, `{&#34;name&#34;:&#34;miya&#34;,&#34;count&#34;:3}`) {
		t.Fatalf("json source unexpected: %q", body)
	}

	// 8. Go source file renders styled 1-indexed viewer without toggle pill; ?raw=1 stays plain text.
	resp, body = getDoc(t, client, origin+"/main.go", nil)
	if !strings.Contains(body, `class="ln">1</td>`) || !strings.Contains(body, `class="ln">2</td>`) || strings.Contains(body, `class="pill"`) {
		t.Fatalf("go source view unexpected: %q", body)
	}
	resp, body = getDoc(t, client, origin+"/main.go?raw=1", nil)
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") || body != "package main\nfunc main() {}\n" {
		t.Fatalf("raw file altered: %v %q", resp.Header, body)
	}
}

func TestMobilePreviewSingleRemoteHTMLAndMarkdown(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Simulate remote/file.go strict CSP and text/markdown MIME type.
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
		switch r.URL.Path {
		case "/report.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Disposition", `inline; filename="report.html"`)
			_, _ = io.WriteString(w, "<!doctype html><h1>Standalone HTML</h1><script>document.body.dataset.ok='1'</script>")
		case "/notes.md":
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			w.Header().Set("Content-Disposition", `inline; filename="notes.md"`)
			_, _ = io.WriteString(w, "# Remote Notes\n\n**Preview works**")
		default:
			http.NotFound(w, r)
		}
	})

	_, client, origin := startTestMobilePreviewProxy(t, true, mux)

	// Remote HTML preview relaxes restrictive CSP into interactive sandbox without allow-same-origin.
	resp, body := getDoc(t, client, origin+"/report.html", nil)
	csp := resp.Header.Get("Content-Security-Policy")
	if resp.StatusCode != 200 || !strings.Contains(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("remote html preview CSP unexpected: %d %q", resp.StatusCode, csp)
	}
	if !strings.Contains(body, "<h1>Standalone HTML</h1>") {
		t.Fatalf("remote html body unexpected: %q", body)
	}
	// Switching remote HTML to source view works too.
	resp, body = getDoc(t, client, origin+"/report.html?miya_view=source", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "&lt;h1&gt;Standalone HTML&lt;/h1&gt;") {
		t.Fatalf("remote html source unexpected: %d %q", resp.StatusCode, body)
	}

	// Remote Markdown renders as text/html preview instead of triggering text/markdown download.
	resp, body = getDoc(t, client, origin+"/notes.md", nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || !strings.Contains(body, "<h1>Remote Notes</h1>") || !strings.Contains(body, "<strong>Preview works</strong>") {
		t.Fatalf("remote markdown preview unexpected: %d %v %q", resp.StatusCode, resp.Header, body)
	}
}
