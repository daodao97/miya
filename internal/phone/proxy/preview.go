package proxy

import (
	"bytes"
	"encoding/json"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/text/language"

	"miya/locales"
)

const (
	maxPreviewBytes = 4 << 20
	viewQueryParam  = "miya_view"
	viewPreview     = "preview"
	viewSource      = "source"
)

// EnableMobilePreview renders rich HTML previews (Markdown, SVG, formatted
// JSON, styled source code, and sandboxed single-file HTML) for top-level
// document navigations in the mobile file viewer while keeping subresources,
// range requests, and downloads untouched.
func (p *PhoneFileProxy) EnableMobilePreview() {
	p.mobilePreview = true
}

func previewKind(urlPath string) string {
	base := path.Base(urlPath)
	ext := strings.ToLower(path.Ext(base))
	switch ext {
	case ".md", ".markdown", ".mdx":
		return "markdown"
	case ".html", ".htm":
		return "html"
	case ".svg":
		return "svg"
	case ".json":
		return "json"
	case ".go", ".kt", ".kts", ".java", ".swift", ".c", ".h", ".m", ".mm", ".cc", ".cpp", ".hpp",
		".py", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".rs", ".rb", ".php", ".sh", ".bash", ".zsh",
		".css", ".scss", ".less", ".xml", ".yaml", ".yml", ".toml", ".ini", ".conf", ".cfg",
		".sql", ".csv", ".tsv", ".txt", ".log", ".mod", ".sum", ".env", ".gitignore", ".dockerfile":
		return "source"
	}
	switch strings.ToLower(base) {
	case "makefile", "dockerfile", "license", "readme", "changelog":
		return "source"
	}
	return ""
}

func isToggleableKind(kind string) bool {
	return kind == "markdown" || kind == "html" || kind == "svg" || kind == "json"
}

func isDocumentNavigation(r *http.Request) bool {
	if r.URL.Query().Get(viewQueryParam) != "" {
		return true
	}
	if dest := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest"))); dest != "" {
		return dest == "document"
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

func requestLanguage(r *http.Request) string {
	preferred, _, _ := language.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
	tags := make([]string, len(preferred))
	for i, tag := range preferred {
		tags[i] = tag.String()
	}
	lang := i18n.Match(tags, locales.Catalog.Languages())
	if lang == "" {
		lang = locales.Catalog.Source()
	}
	return lang
}

func (p *PhoneFileProxy) serveWithMobilePreview(w http.ResponseWriter, r *http.Request, serve http.Handler) {
	if !p.mobilePreview || r.Method != http.MethodGet ||
		strings.HasSuffix(r.URL.Path, "/") ||
		r.URL.Query().Get("download") == "1" ||
		r.URL.Query().Get("raw") == "1" ||
		r.Header.Get("Range") != "" ||
		!isDocumentNavigation(r) {
		serve.ServeHTTP(w, r)
		return
	}

	kind := previewKind(r.URL.Path)
	view := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(viewQueryParam)))
	wantSource := view == viewSource

	// HTML preview renders the HTML directly. Project HTML keeps full
	// same-origin asset loading; single remote HTML relaxes the upstream
	// default-src 'none' CSP into an interactive sandboxed preview.
	if kind == "html" && !wantSource {
		if p.singleFile {
			serve.ServeHTTP(&remoteHTMLPreviewWriter{ResponseWriter: w}, r)
			return
		}
		serve.ServeHTTP(w, r)
		return
	}

	// Capture upstream response so we can safely pass through errors,
	// attachments, binary files, directory redirects, or oversized payloads.
	cap := newPreviewCapture(w, maxPreviewBytes)
	serve.ServeHTTP(cap, r)
	if cap.passthrough {
		return
	}
	if cap.status != http.StatusOK || isAttachmentDisposition(cap.header.Get("Content-Disposition")) {
		cap.flushRaw()
		return
	}

	ct := strings.ToLower(cap.header.Get("Content-Type"))
	if kind == "" {
		if strings.HasPrefix(ct, "text/plain") {
			kind = "source"
		} else {
			cap.flushRaw()
			return
		}
	}
	// If upstream already rendered a directory page or unrelated HTML for a
	// non-HTML path, pass it through unchanged.
	if kind != "html" && strings.HasPrefix(ct, "text/html") {
		cap.flushRaw()
		return
	}

	name := path.Base(r.URL.Path)
	lang := requestLanguage(r)
	toggleLabel, toggleURL := "", ""
	if isToggleableKind(kind) {
		if wantSource {
			toggleLabel = locales.TextIn(lang, "Preview")
			toggleURL = previewToggleURL(r.URL, false)
		} else {
			toggleLabel = locales.TextIn(lang, "Source")
			toggleURL = previewToggleURL(r.URL, true)
		}
	}

	var rendered bytes.Buffer
	csp := "default-src 'none'; style-src 'unsafe-inline'; base-uri 'self'; frame-ancestors 'none'"

	switch {
	case kind == "markdown" && !wantSource:
		doc := parser.New(parser.Default | parser.ExtFrontmatter)
		doc.Set(cap.buf.String())
		csp = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data: https: http:; font-src 'self' data:; base-uri 'self'; frame-ancestors 'none'"
		_ = markdownPreviewTemplate.Execute(&rendered, previewPageData{
			Language:    lang,
			Title:       name,
			ToggleLabel: toggleLabel,
			ToggleURL:   toggleURL,
			BodyHTML:    template.HTML(doc.HTML()),
		})
	case kind == "svg" && !wantSource:
		csp = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; base-uri 'self'; frame-ancestors 'none'"
		_ = svgPreviewTemplate.Execute(&rendered, previewPageData{
			Language:    lang,
			Title:       name,
			ToggleLabel: toggleLabel,
			ToggleURL:   toggleURL,
			RawURL:      rawAssetURL(r.URL),
		})
	case kind == "json" && !wantSource:
		src := cap.buf.String()
		var formatted bytes.Buffer
		if json.Indent(&formatted, cap.buf.Bytes(), "", "  ") == nil {
			src = formatted.String()
		}
		_ = sourcePreviewTemplate.Execute(&rendered, sourcePageData{
			Language:    lang,
			Title:       name,
			ToggleLabel: toggleLabel,
			ToggleURL:   toggleURL,
			Lines:       splitSourceLines(src),
		})
	default:
		_ = sourcePreviewTemplate.Execute(&rendered, sourcePageData{
			Language:    lang,
			Title:       name,
			ToggleLabel: toggleLabel,
			ToggleURL:   toggleURL,
			Lines:       splitSourceLines(cap.buf.String()),
		})
	}

	h := w.Header()
	h.Del("Content-Length")
	h.Del("Content-Disposition")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(rendered.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(rendered.Bytes())
}

func previewToggleURL(u *url.URL, toSource bool) string {
	q := u.Query()
	q.Del("raw")
	q.Del("download")
	if toSource {
		q.Set(viewQueryParam, viewSource)
	} else {
		q.Del(viewQueryParam)
	}
	target := u.EscapedPath()
	if enc := q.Encode(); enc != "" {
		return target + "?" + enc
	}
	return target
}

func rawAssetURL(u *url.URL) string {
	q := u.Query()
	q.Del(viewQueryParam)
	q.Del("download")
	q.Set("raw", "1")
	return u.EscapedPath() + "?" + q.Encode()
}

func isAttachmentDisposition(value string) bool {
	if value == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return strings.Contains(strings.ToLower(value), "attachment")
	}
	return strings.EqualFold(mediaType, "attachment")
}

func splitSourceLines(src string) []sourceLine {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.TrimSuffix(src, "\n")
	if src == "" {
		return []sourceLine{{Number: 1}}
	}
	raw := strings.Split(src, "\n")
	out := make([]sourceLine, len(raw))
	for i, line := range raw {
		out[i] = sourceLine{Number: i + 1, Text: line}
	}
	return out
}

// remoteHTMLPreviewWriter relaxes the strict desktop remote-file CSP for
// isolated single-file HTML previews on the phone so inline scripts, styles,
// canvas, SVG, and data images work inside WKWebView without exposing the
// loopback proxy cookie (sandbox omits allow-same-origin).
type remoteHTMLPreviewWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

const remoteHTMLPreviewCSP = "sandbox allow-scripts allow-forms allow-modals; default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval' blob: https:; style-src 'unsafe-inline' blob: https:; img-src data: blob: https: http:; font-src data: https:; media-src data: blob: https:; connect-src 'none'"

func (w *remoteHTMLPreviewWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.wroteHeader = true
		if code == http.StatusOK && !isAttachmentDisposition(w.Header().Get("Content-Disposition")) {
			w.Header().Set("Content-Security-Policy", remoteHTMLPreviewCSP)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Del("Content-Disposition")
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *remoteHTMLPreviewWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

type previewCapture struct {
	dst         http.ResponseWriter
	header      http.Header
	status      int
	buf         bytes.Buffer
	limit       int
	passthrough bool
}

func newPreviewCapture(dst http.ResponseWriter, limit int) *previewCapture {
	return &previewCapture{dst: dst, header: make(http.Header), status: http.StatusOK, limit: limit}
}

func (c *previewCapture) Header() http.Header {
	if c.passthrough {
		return c.dst.Header()
	}
	return c.header
}

func (c *previewCapture) WriteHeader(code int) {
	if c.passthrough {
		c.dst.WriteHeader(code)
		return
	}
	c.status = code
	if code != http.StatusOK || isAttachmentDisposition(c.header.Get("Content-Disposition")) {
		c.switchToPassthrough()
		return
	}
	if cl, err := strconv.Atoi(c.header.Get("Content-Length")); err == nil && cl > c.limit {
		c.switchToPassthrough()
	}
}

func (c *previewCapture) Write(p []byte) (int, error) {
	if c.passthrough {
		return c.dst.Write(p)
	}
	if c.buf.Len()+len(p) > c.limit {
		c.switchToPassthrough()
		return c.dst.Write(p)
	}
	return c.buf.Write(p)
}

func (c *previewCapture) switchToPassthrough() {
	if c.passthrough {
		return
	}
	c.passthrough = true
	copyHeaders(c.dst.Header(), c.header)
	c.dst.WriteHeader(c.status)
	if c.buf.Len() > 0 {
		_, _ = c.dst.Write(c.buf.Bytes())
		c.buf.Reset()
	}
}

func (c *previewCapture) flushRaw() {
	if c.passthrough {
		return
	}
	c.passthrough = true
	copyHeaders(c.dst.Header(), c.header)
	c.dst.WriteHeader(c.status)
	if c.buf.Len() > 0 {
		_, _ = c.dst.Write(c.buf.Bytes())
		c.buf.Reset()
	}
}

func copyHeaders(dst, src http.Header) {
	for k, vals := range src {
		dst[k] = append([]string(nil), vals...)
	}
}

type previewPageData struct {
	Language    string
	Title       string
	ToggleLabel string
	ToggleURL   string
	BodyHTML    template.HTML
	RawURL      string
}

type sourceLine struct {
	Number int
	Text   string
}

type sourcePageData struct {
	Language    string
	Title       string
	ToggleLabel string
	ToggleURL   string
	Lines       []sourceLine
}

const previewBaseCSS = `
:root{
  --bg:#ffffff;--surface:#f2f2f7;--code-bg:#f6f8fa;--ink:#141416;--muted:#6e6e73;
  --border:#e5e5ea;--sep:#c6c6c8;--link:#007aff;--quote:#c6c6c8;
  --note:#007aff;--tip:#34c759;--important:#8957e5;--warn:#ff9500;--caution:#ff3b30;
}
@media(prefers-color-scheme:dark){
  :root{
    --bg:#000000;--surface:#1c1c1e;--code-bg:#141416;--ink:#f5f5f7;--muted:#8e8e93;
    --border:#2c2c2e;--sep:#38383a;--link:#0a84ff;--quote:#48484a;
    --note:#0a84ff;--tip:#30d158;--important:#a371f7;--warn:#ff9f0a;--caution:#ff453a;
  }
}
*{box-sizing:border-box;-webkit-tap-highlight-color:transparent}
html,body{margin:0;padding:0;background:var(--bg);color:var(--ink);font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text",system-ui,sans-serif;-webkit-text-size-adjust:100%}
.bar{position:sticky;top:0;z-index:10;display:flex;align-items:center;justify-content:space-between;gap:12px;padding:10px calc(16px + env(safe-area-inset-right)) 10px calc(16px + env(safe-area-inset-left));background:var(--bg);border-bottom:0.5px solid var(--border)}
.fname{font-size:13px;font-weight:500;color:var(--muted);min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.pill{flex:0 0 auto;display:inline-flex;align-items:center;justify-content:center;min-height:30px;padding:0 12px;border-radius:15px;font-size:13px;font-weight:500;color:var(--link);background:var(--surface);text-decoration:none}
.pill:active{opacity:.65}
`

var markdownPreviewTemplate = template.Must(template.New("md-preview").Parse(`<!doctype html>
<html lang="{{.Language}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<meta name="color-scheme" content="light dark">
<title>{{.Title}}</title>
<style>` + previewBaseCSS + `
main{max-width:740px;margin:0 auto;padding:18px calc(16px + env(safe-area-inset-right)) calc(36px + env(safe-area-inset-bottom)) calc(16px + env(safe-area-inset-left));font-size:16px;line-height:1.65;word-wrap:break-word;overflow-wrap:anywhere}
h1,h2,h3,h4,h5,h6{margin:1.35em 0 .55em;font-weight:650;line-height:1.3;letter-spacing:-0.01em}
main>:first-child{margin-top:0}
h1{font-size:24px;padding-bottom:.3em;border-bottom:0.5px solid var(--border)}
h2{font-size:20px;padding-bottom:.25em;border-bottom:0.5px solid var(--border)}
h3{font-size:17.5px}
h4{font-size:16px}
p{margin:.75em 0}
a{color:var(--link);text-decoration:none}
a:active{text-decoration:underline}
ul,ol{margin:.7em 0;padding-left:1.5em}
li{margin:.3em 0}
li>p{margin:.35em 0}
input[type=checkbox]{margin:0 .45em 0 -1.35em;vertical-align:middle;accent-color:var(--link)}
blockquote{margin:.9em 0;padding:.15em 0 .15em 14px;border-left:3px solid var(--quote);color:var(--muted)}
blockquote>p:first-child{margin-top:0}
blockquote>p:last-child{margin-bottom:0}
code{font-family:ui-monospace,"SF Mono",Menlo,monospace;font-size:.87em;background:var(--surface);padding:2px 5px;border-radius:5px}
pre{margin:.9em 0;padding:12px 14px;background:var(--code-bg);border:0.5px solid var(--border);border-radius:10px;overflow-x:auto;-webkit-overflow-scrolling:touch}
pre code{background:none;padding:0;border-radius:0;font-size:13.5px;line-height:1.55;white-space:pre;overflow-wrap:normal;word-wrap:normal}
hr{border:0;border-top:0.5px solid var(--border);margin:1.4em 0}
img{max-width:100%;height:auto;border-radius:8px;display:block;margin:.8em 0}
table{display:block;width:100%;overflow-x:auto;-webkit-overflow-scrolling:touch;border-collapse:collapse;margin:1em 0;font-size:14.5px}
th,td{padding:8px 11px;border:0.5px solid var(--border);text-align:left;white-space:nowrap}
th{background:var(--surface);font-weight:600}
.markdown-alert{margin:1em 0;padding:10px 14px;border-radius:10px;background:var(--surface);border-left:3px solid var(--note)}
.markdown-alert-title{margin:0 0 4px;font-size:13px;font-weight:600;color:var(--note)}
.markdown-alert-tip{border-left-color:var(--tip)}.markdown-alert-tip .markdown-alert-title{color:var(--tip)}
.markdown-alert-important{border-left-color:var(--important)}.markdown-alert-important .markdown-alert-title{color:var(--important)}
.markdown-alert-warning{border-left-color:var(--warn)}.markdown-alert-warning .markdown-alert-title{color:var(--warn)}
.markdown-alert-caution{border-left-color:var(--caution)}.markdown-alert-caution .markdown-alert-title{color:var(--caution)}
</style>
</head>
<body>
{{if .ToggleURL}}<header class="bar"><span class="fname">{{.Title}}</span><a class="pill" href="{{.ToggleURL}}">{{.ToggleLabel}}</a></header>{{end}}
<main>{{.BodyHTML}}</main>
</body>
</html>`))

var svgPreviewTemplate = template.Must(template.New("svg-preview").Parse(`<!doctype html>
<html lang="{{.Language}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<meta name="color-scheme" content="light dark">
<title>{{.Title}}</title>
<style>` + previewBaseCSS + `
main{min-height:calc(100vh - 54px);display:flex;align-items:center;justify-content:center;padding:20px calc(16px + env(safe-area-inset-right)) calc(32px + env(safe-area-inset-bottom)) calc(16px + env(safe-area-inset-left))}
.stage{width:100%;max-width:740px;padding:20px;border-radius:14px;background:var(--surface);border:0.5px solid var(--border);display:flex;align-items:center;justify-content:center}
.stage img{max-width:100%;max-height:76vh;height:auto;display:block}
</style>
</head>
<body>
{{if .ToggleURL}}<header class="bar"><span class="fname">{{.Title}}</span><a class="pill" href="{{.ToggleURL}}">{{.ToggleLabel}}</a></header>{{end}}
<main><div class="stage"><img src="{{.RawURL}}" alt="{{.Title}}"></div></main>
</body>
</html>`))

var sourcePreviewTemplate = template.Must(template.New("source-preview").Parse(`<!doctype html>
<html lang="{{.Language}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<meta name="color-scheme" content="light dark">
<title>{{.Title}}</title>
<style>` + previewBaseCSS + `
main{padding:12px calc(12px + env(safe-area-inset-right)) calc(32px + env(safe-area-inset-bottom)) calc(12px + env(safe-area-inset-left));overflow-x:auto;-webkit-overflow-scrolling:touch}
table{border-collapse:collapse;width:100%;font-family:ui-monospace,"SF Mono",Menlo,monospace;font-size:13px;line-height:1.55;font-variant-numeric:tabular-nums}
td{padding:0;vertical-align:top}
.ln{user-select:none;-webkit-user-select:none;text-align:right;color:var(--muted);padding-right:12px;width:1%;white-space:nowrap;opacity:.65}
.code{white-space:pre;color:var(--ink)}
</style>
</head>
<body>
{{if .ToggleURL}}<header class="bar"><span class="fname">{{.Title}}</span><a class="pill" href="{{.ToggleURL}}">{{.ToggleLabel}}</a></header>{{end}}
<main><table><tbody>{{range .Lines}}<tr><td class="ln">{{.Number}}</td><td class="code">{{.Text}}</td></tr>{{end}}</tbody></table></main>
</body>
</html>`))
