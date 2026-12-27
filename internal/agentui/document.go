// Package agentui manages HTML documents produced by interactive agent calls.
// The service stores snapshots. Clients never receive a workspace file server.
package agentui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	MaxDocument = 2 << 20
	MaxData     = 64 << 10
)

type Args struct {
	ID        string          `json:"id,omitempty"`
	Title     string          `json:"title,omitempty"`
	Display   string          `json:"display,omitempty"`
	HTML      string          `json:"html,omitempty"`
	Path      string          `json:"path,omitempty"`
	Assets    []string        `json:"assets,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	Wait      bool            `json:"waitForResponse,omitempty"`
	WaitEvent bool            `json:"waitForEvent,omitempty"`
	After     uint64          `json:"after,omitempty"`
}

func Parse(tool string, raw json.RawMessage) (Args, error) {
	var a Args
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&a); err != nil || d.Decode(new(any)) != io.EOF {
		return a, errors.New("invalid UI arguments")
	}
	if len(a.Title) > 256 || strings.ContainsAny(a.Title, "\r\n\x00") || len(a.Data) > MaxData || len(a.HTML) > MaxDocument || len(a.Assets) > 64 || len(a.ID) > 64 || (a.Wait && a.WaitEvent) {
		return a, errors.New("invalid UI title, size or wait mode")
	}
	if a.Display != "" && a.Display != "inline" && a.Display != "panel" && a.Display != "fullscreen" {
		return a, errors.New("invalid display mode")
	}
	if a.HTML != "" && a.Path != "" || len(a.Assets) > 0 && a.Path == "" {
		return a, errors.New("use html or path, assets require path")
	}
	if a.Path != "" && (!local(a.Path) || !strings.EqualFold(path.Ext(a.Path), ".html") && !strings.EqualFold(path.Ext(a.Path), ".htm")) {
		return a, errors.New("use a workspace-relative HTML path")
	}
	for _, name := range a.Assets {
		if !local(name) || AssetType(name) == "" {
			return a, fmt.Errorf("unsupported UI asset %q", name)
		}
	}
	switch tool {
	case "show_ui":
		if a.ID != "" || a.After != 0 || a.Path == "" && strings.TrimSpace(a.HTML) == "" {
			return a, errors.New("show_ui requires html or path and creates its own ID")
		}
	case "update_ui", "close_ui":
		if a.ID == "" {
			return a, errors.New("UI id is required")
		}
		if tool == "close_ui" {
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 {
				return a, errors.New("close_ui accepts only id")
			}
		}
	default:
		return a, errors.New("unknown UI tool")
	}
	return a, nil
}

func local(name string) bool {
	return len(name) <= 1024 && name != "." && fs.ValidPath(name) && !strings.ContainsAny(name, "\\:\x00?#") && filepath.IsLocal(filepath.FromSlash(name))
}

var assetTypes = map[string]string{
	".js": "text/javascript", ".mjs": "text/javascript", ".css": "text/css",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".svg": "image/svg+xml",
	".woff": "font/woff", ".woff2": "font/woff2", ".avif": "image/avif",
}

func AssetType(name string) string {
	return assetTypes[strings.ToLower(path.Ext(name))]
}

type Document struct {
	HTML   string            `json:"html"`
	Assets map[string][]byte `json:"assets,omitempty"`
	Data   json.RawMessage   `json:"data,omitempty"`
}

type source struct {
	root, file string
	assets     []string
	stamps     map[string]fs.FileInfo
}

// Skip unchanged saves without rereading the entire bundle on each tick.
func (s *source) changed() bool {
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return false
	}
	defer root.Close()
	for name, prev := range s.stamps {
		next, err := root.Lstat(name)
		if err != nil || !os.SameFile(prev, next) || !prev.ModTime().Equal(next.ModTime()) || prev.Size() != next.Size() {
			return true
		}
	}
	return false
}

func (s *source) read() (Document, error) {
	var doc Document
	if !filepath.IsAbs(s.root) {
		return doc, errors.New("workspace is unavailable")
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return doc, err
	}
	defer root.Close()
	stamps := map[string]fs.FileInfo{}
	left := int64(MaxDocument)
	read := func(name string) ([]byte, error) {
		name = filepath.FromSlash(name)
		info, err := root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > left {
			return nil, errors.New("UI files must be regular files totaling at most 2 MiB")
		}
		f, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil || !os.SameFile(info, actual) {
			return nil, errors.New("UI file changed while opening")
		}
		stamps[name] = actual
		data, err := io.ReadAll(io.LimitReader(f, left+1))
		left -= int64(len(data))
		if left < 0 {
			return nil, errors.New("UI files exceed 2 MiB")
		}
		return data, err
	}
	b, err := read(s.file)
	if err != nil {
		return doc, err
	}
	if !utf8.Valid(b) || len(bytes.TrimSpace(b)) == 0 {
		return doc, errors.New("expected nonempty UTF-8 HTML")
	}
	doc.HTML = string(b)
	if len(s.assets) > 0 {
		doc.Assets = make(map[string][]byte)
	}
	for _, name := range s.assets {
		b, err := read(path.Join(path.Dir(s.file), name))
		if err != nil {
			return doc, err
		}
		doc.Assets[name] = b
	}
	s.stamps = stamps
	return doc, nil
}
