package server

import (
	"net/url"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"

	"miya/internal/chat/model"
)

// CanonicalLocalImageURI normalizes a local absolute path or file:// URI to a
// canonical file:// URI for phone image authorization and caching. Non-local
// URLs (http/https/data/relative paths) return "".
func CanonicalLocalImageURI(src string) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if strings.HasPrefix(src, "file://") {
		u, err := url.Parse(src)
		if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || !filepath.IsAbs(u.Path) {
			return ""
		}
		return (&url.URL{Scheme: "file", Path: filepath.Clean(u.Path)}).String()
	}
	if filepath.IsAbs(src) {
		return (&url.URL{Scheme: "file", Path: filepath.Clean(src)}).String()
	}
	return ""
}

// MessageImageSources returns every image source authorized by m: explicit
// attachment entries in m.Images plus local image destinations embedded in
// Markdown paragraphs/lists/quotes/tables (ignoring code blocks and non-local URLs).
func MessageImageSources(m model.Message) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(src string) {
		if src == "" || seen[src] {
			return
		}
		seen[src] = true
		out = append(out, src)
	}
	for _, src := range m.Images {
		add(src)
		if canon := CanonicalLocalImageURI(src); canon != "" {
			add(canon)
		}
	}
	addMarkdown := func(text string) {
		if !strings.Contains(text, "![") {
			return
		}
		doc := parser.Parse(text)
		for i := 0; i < doc.Len(); i++ {
			for _, in := range doc.Inlines(i) {
				if in.Kind != parser.Image || in.Pending || in.Dest == "" {
					continue
				}
				if canon := CanonicalLocalImageURI(in.Dest); canon != "" {
					add(canon)
				}
			}
		}
	}
	addMarkdown(m.Content)
	if m.Presentation != nil && m.Presentation.Content != "" && m.Presentation.Content != m.Content {
		addMarkdown(m.Presentation.Content)
	}
	return out
}

// MessageHasImage reports whether m authorizes phone preview access to src.
func MessageHasImage(m model.Message, src string) bool {
	if src == "" {
		return false
	}
	canon := CanonicalLocalImageURI(src)
	for _, allowed := range MessageImageSources(m) {
		if allowed == src || (canon != "" && allowed == canon) {
			return true
		}
	}
	return false
}
