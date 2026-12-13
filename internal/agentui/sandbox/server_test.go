package sandbox

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"miya/internal/agentui"
)

func TestDocumentIsolation(t *testing.T) {
	doc := agentui.Document{HTML: "<h1>Demo</h1>", Data: json.RawMessage(`"</script><script>oops()</script>"`), Assets: map[string][]byte{"view.js": []byte("ok")}}
	called, height := 0, 0
	s, err := Start(doc, Options{Resize: func(h int) { height = h }, Event: func(q agentui.Request) error {
		if q.Action != "submit" || string(q.Data) != "true" {
			t.Fatal(q)
		}
		called++
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	origin := "http://" + s.host
	get := func(path string, code int) string {
		t.Helper()
		res, err := http.Get(origin + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != code {
			t.Fatal(path, res.Status)
		}
		if path == s.frame+"index.html" {
			policy := res.Header.Get("Content-Security-Policy")
			for _, required := range []string{"sandbox allow-scripts;", "script-src 'unsafe-inline' " + origin + s.frame, "connect-src 'none'", "base-uri 'none'", "form-action 'none'", "default-src 'none'"} {
				if !strings.Contains(policy, required) {
					t.Fatal(policy)
				}
			}
			if strings.Contains(policy, "allow-same-origin") {
				t.Fatal(policy)
			}
		}
		return string(body)
	}
	host := get(s.base, 200)
	if s.FrameURL() != origin+s.frame+"index.html" || !strings.Contains(host, `src="`+strings.TrimPrefix(s.FrameURL(), origin)+`"`) {
		t.Fatal("native navigation allowlist must match the sandbox iframe")
	}
	page := get(s.frame+"index.html", 200)
	if !strings.Contains(host, `iframe sandbox="allow-scripts"`) || !strings.Contains(host, "new EventSource") || strings.Contains(host, "<h1>Demo") || strings.Contains(page, s.base) || strings.Contains(page, "<script>oops()") || !strings.Contains(page, "window.miya") || strings.Contains(page, "pointer-events:none") {
		t.Fatal("document boundary failed")
	}
	if get(s.frame+"view.js", 200) != "ok" {
		t.Fatal("missing asset")
	}
	get(s.frame+"other.js", 404)
	get(s.frame+"../other", 404)
	get("/", 404)
	post := func(host, src, body string, header bool) int {
		req := httptest.NewRequest("POST", s.URL+"event", strings.NewReader(body))
		req.Host = host
		req.Header.Set("Origin", src)
		if header {
			req.Header.Set("X-Miya-UI", "1")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code
	}
	const valid = `{"action":"submit","data":true}`
	if post(s.host, "null", valid, true) < 400 || post("wrong", origin, valid, true) < 400 || post(s.host, origin, valid, false) < 400 {
		t.Fatal("missing host or origin guard")
	}
	for _, body := range []string{`{"action":"read"}`, `{"action":"reopen"}`, `{"action":"close","id":"other"}`, `{"action":"submit","version":1}`, `{"action":"submit","data":"` + strings.Repeat("a", agentui.MaxData+1) + `"}`} {
		if post(s.host, origin, body, true) < 400 {
			t.Fatal("untrusted operation passed")
		}
	}
	if code := post(s.host, origin, `{"action":"resize","data":814}`, true); code != 204 || height != 814 || called != 0 {
		t.Fatalf("resize must preserve the requested height locally: code=%d height=%d calls=%d", code, height, called)
	}
	code := post(s.host, origin, valid, true)
	if code != 204 || called != 1 {
		t.Fatalf("code=%d calls=%d", code, called)
	}
}
