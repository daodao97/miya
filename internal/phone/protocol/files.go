package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path/filepath"
	"strings"
)

const (
	ProjectIconFile     = ".miya-project-icon"
	ProjectIconTemplate = "X-Miya-Icon-Template"
)

// ProjectFileID is the stable project prefix used by both file servers and proxies.
func ProjectFileID(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:16])
}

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
