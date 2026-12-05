package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"image/png"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"golang.org/x/text/language"

	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	projectfiles "miya/internal/project/files"
	projecticon "miya/internal/project/icon"
	"miya/internal/runtime/tracker"
	webservice "miya/internal/runtime/web"
	"miya/locales"
)

type DesktopFileServer struct {
	Projects    func(context.Context) ([]FileProject, error)
	WebServices func(context.Context, string) ([]webservice.Service, error)
	Runtime     func(context.Context, model.ThreadRef, string) (tracker.ConversationRuntime, error)
}

func (s DesktopFileServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Only viewing and downloading are supported", http.StatusMethodNotAllowed)
		return
	}
	// Do not normalize traversal into a different file or accept OS separators.
	for _, part := range strings.Split(r.URL.Path, "/") {
		if part == ".." || strings.ContainsAny(part, "\\\x00") {
			http.Error(w, "Invalid path", 400)
			return
		}
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	timeout := 5 * time.Second
	if parts[1] == webservice.ProjectFile || parts[1] == ".miya-runtime" || parts[1] == phoneproto.ProjectIconFile {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	projects, err := s.Projects(ctx)
	if err != nil {
		http.Error(w, "Desktop is not responding. Try again later.", 503)
		return
	}
	var project FileProject
	for _, p := range projects {
		if p.ID == parts[0] {
			project = p
			break
		}
	}
	if project.Path == "" {
		http.NotFound(w, r)
		return
	}
	if parts[1] == phoneproto.ProjectIconFile {
		if project.HideIcon {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		serveProjectIcon(ctx, w, r, project)
		return
	}
	if parts[1] == ".miya-runtime" {
		if s.Runtime == nil {
			http.NotFound(w, r)
			return
		}
		ref, ok := model.ParseThreadURL(r.URL.Query().Get("ref"))
		if !ok {
			http.Error(w, "Invalid conversation identity", 400)
			return
		}
		result, err := s.Runtime(ctx, ref, project.Path)
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != "HEAD" {
			_ = json.NewEncoder(w).Encode(result)
		}
		return
	}
	if parts[1] == webservice.ProjectFile {
		discover := s.WebServices
		if discover == nil {
			discover = webservice.Discover
		}
		services, err := discover(ctx, project.Path)
		if err != nil {
			http.Error(w, "Unable to find project web services. Refresh or enter a port manually.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != "HEAD" {
			_ = json.NewEncoder(w).Encode(services)
		}
		return
	}
	root, err := os.OpenRoot(project.Path)
	if err != nil {
		http.Error(w, "Project directory unavailable", 404)
		return
	}
	defer root.Close()
	if parts[1] == ".miya-references" {
		files, err := projectfiles.IndexProjectFiles(ctx, project.Path)
		if err != nil {
			http.Error(w, "Unable to search project files. Try again later.", http.StatusServiceUnavailable)
			return
		}
		// Keep suggestions inside the selected project, including when rg
		// reports a symlink or a file disappears during indexing.
		valid := files[:0]
		for _, name := range files {
			if ctx.Err() != nil {
				http.Error(w, "File search timed out", http.StatusServiceUnavailable)
				return
			}
			if info, err := root.Stat(name); err == nil && info.Mode().IsRegular() {
				valid = append(valid, name)
			}
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != "HEAD" {
			_ = json.NewEncoder(w).Encode(composer.FileChoices(valid, r.URL.Query().Get("q")))
		}
		return
	}
	name := strings.TrimSuffix(parts[1], "/")
	if name == "" {
		name = "."
	}
	before, err := root.Stat(name)
	if err != nil || !before.IsDir() && !before.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	file, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			u := *r.URL
			u.Path += "/"
			http.Redirect(w, r, u.String(), http.StatusMovedPermanently)
			return
		}
		entries, err := file.ReadDir(-1)
		if err != nil {
			http.Error(w, "Unable to read directory", 403)
			return
		}
		s.directory(w, r, project, root, name, entries)
		return
	}
	if !info.Mode().IsRegular() {
		http.Error(w, "Unable to preview this file", 403)
		return
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()}))
	}
	// Source and Markdown remain readable; HTML keeps its browser MIME type.
	ext := strings.ToLower(filepath.Ext(info.Name()))
	if PlainFileExtension(ext) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func serveProjectIcon(ctx context.Context, w http.ResponseWriter, r *http.Request, project FileProject) {
	graphic := projecticon.Load(ctx, project.Path, project.Name)
	if ctx.Err() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if graphic == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	if graphic.Template {
		w.Header().Set(phoneproto.ProjectIconTemplate, "true")
	}
	if r.Method != http.MethodHead {
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, graphic.Image); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = encoded.WriteTo(w)
	}
}

func (s DesktopFileServer) directory(w http.ResponseWriter, r *http.Request, project FileProject, root *os.Root, name string, entries []fs.DirEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	preferred, _, _ := language.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
	tags := make([]string, len(preferred))
	for i, tag := range preferred {
		tags[i] = tag.String()
	}
	lang := i18n.Match(tags, locales.Catalog.Languages())
	if lang == "" {
		lang = locales.Catalog.Source()
	}
	text := func(source string) string { return locales.TextIn(lang, source) }
	data := FileDirectory{Project: project.Name, Path: "/", Language: lang, FilesLabel: text("Files"), ParentLabel: text("Parent folder"), DownloadLabel: text("Download"), EmptyLabel: text("This folder is empty")}
	if name != "." {
		data.Path = "/" + name
	}
	if name != "." {
		data.Parent = "../"
	}
	for _, entry := range entries {
		relative := entry.Name()
		if name != "." {
			relative = path.Join(name, relative)
		}
		// os.Root also excludes symlinks that escape the selected project.
		info, err := root.Stat(relative)
		if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
			continue
		}
		item := FileEntry{Name: entry.Name(), Dir: info.IsDir(), Size: FileSize(info.Size())}
		item.URL = url.PathEscape(entry.Name())
		if item.Dir {
			item.URL += "/"
			item.Size = text("Directory")
		} else {
			item.Download = item.URL + "?download=1"
		}
		data.Entries = append(data.Entries, item)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	if r.Method == "HEAD" {
		return
	}
	_ = FileDirectoryTemplate.Execute(w, data)
}

type FileDirectory struct {
	Project, Path, Parent                                        string
	Language, FilesLabel, ParentLabel, DownloadLabel, EmptyLabel string
	Entries                                                      []FileEntry
}

var FileDirectoryTemplate = template.Must(template.New("files").Parse(`<!doctype html><html lang="{{.Language}}"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover"><meta name="color-scheme" content="light dark"><title>{{.Project}} · {{.FilesLabel}}</title><style>:root{--bg:#f2f2f7;--card:#ffffff;--ink:#141416;--muted:#8e8e93;--sep:#c6c6c8;--press:#e5e5ea;--link:#007aff}@media(prefers-color-scheme:dark){:root{--bg:#000000;--card:#1c1c1e;--ink:#f5f5f7;--muted:#8e8e93;--sep:#38383a;--press:#2c2c2e;--link:#0a84ff}}*{box-sizing:border-box;-webkit-tap-highlight-color:transparent}body{font:-apple-system-body;font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text",system-ui,sans-serif;font-size:17px;margin:0;padding:calc(16px + env(safe-area-inset-top)) calc(16px + env(safe-area-inset-right)) calc(28px + env(safe-area-inset-bottom)) calc(16px + env(safe-area-inset-left));background:var(--bg);color:var(--ink)}header{margin:4px 4px 16px}h1{font-size:28px;font-weight:700;letter-spacing:-0.01em;margin:0 0 4px}small{font-size:13px;color:var(--muted);overflow-wrap:anywhere}main{background:var(--card);border-radius:12px;overflow:hidden}article{position:relative;display:flex;align-items:center;min-height:54px;padding:0 16px;gap:12px}article:not(:last-child)::after{content:"";position:absolute;left:50px;right:0;bottom:0;height:0.5px;background:var(--sep)}article:active{background:var(--press)}a{color:var(--ink);text-decoration:none}article>a:first-child{display:flex;align-items:center;gap:12px;flex:1;min-width:0;padding:12px 0;overflow-wrap:anywhere}.ic{width:22px;height:22px;flex:0 0 22px;color:var(--muted)}.ic.dir{color:var(--link)}.meta{min-width:0;flex:1}.name{display:block;font-size:17px;line-height:1.3}.download{color:var(--link);font-size:15px;font-weight:500;padding:12px 0 12px 8px;white-space:nowrap}p{margin:0;padding:24px 16px;text-align:center;color:var(--muted);font-size:15px}</style><header><h1>{{.Project}}</h1><small>{{.Path}}</small></header><main>{{if .Parent}}<article><a href="{{.Parent}}"><svg class="ic dir" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 14l-4-4 4-4"/><path d="M5 10h11a4 4 0 1 1 0 8h-1"/></svg><span class="meta"><span class="name">{{.ParentLabel}}</span></span></a></article>{{end}}{{range .Entries}}<article><a href="{{.URL}}">{{if .Dir}}<svg class="ic dir" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M5 4h4l3 3h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2"/></svg>{{else}}<svg class="ic" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 3v4a1 1 0 0 0 1 1h4"/><path d="M17 21H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h7l5 5v11a2 2 0 0 1-2 2z"/></svg>{{end}}<span class="meta"><span class="name">{{.Name}}</span><small>{{.Size}}</small></span></a>{{if .Download}}<a class="download" href="{{.Download}}">{{$.DownloadLabel}}</a>{{end}}</article>{{else}}<p>{{.EmptyLabel}}</p>{{end}}</main></html>`))

type FileProject struct {
	ID, Name, Path string
	HideIcon       bool
}

func FileSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	if size < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
}

type FileEntry struct {
	Name, URL, Download, Size string
	Dir                       bool
}

func PlainFileExtension(ext string) bool {
	switch ext {
	case ".go", ".kt", ".kts", ".java", ".swift", ".c", ".h", ".m", ".mm", ".cc", ".cpp", ".hpp", ".md", ".markdown", ".txt", ".yaml", ".yml", ".toml", ".ini", ".log", ".sh", ".py", ".ts", ".tsx", ".jsx", ".rs", ".sql", ".csv", ".mod", ".sum":
		return true
	}
	return false
}
