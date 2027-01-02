package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"miya/internal/appmodel"
	"miya/internal/automation"
	msgfmt "miya/internal/chat/presentation"
	projectfiles "miya/internal/project/files"
)

const maxArtifactHashBytes = 16 << 20 // 16 MiB cap per deliverable hash

func (c *Controller) allowedArtifactRoots() map[string]bool {
	roots := map[string]bool{}
	add := func(path string) {
		if path == "" {
			return
		}
		clean := filepath.Clean(path)
		if !filepath.IsAbs(clean) || filepath.Dir(clean) == clean || c.isInternalWorkspace(clean) {
			return
		}
		roots[clean] = true
	}
	if c.Projects != nil {
		for _, p := range c.Projects() {
			add(p.Path)
		}
	}
	add(c.Cwd)
	return roots
}

func (c *Controller) canOpenProjectGit(path string) bool {
	if path == "" {
		return false
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) || filepath.Dir(clean) == clean || c.isInternalWorkspace(clean) {
		return false
	}
	return c.hasHostProject(clean)
}

// ResolveWorkArtifacts validates each artifact path against workspace and the
// caller's authorized project roots. Arbitrary paths, traversal, symlinks
// escaping the workspace, missing files, and unreadable/non-regular entries
// are explicitly tagged and never marked ready.
func ResolveWorkArtifacts(allowedRoots map[string]bool, workspace string, raw []string, liveOnly bool) []appmodel.WorkArtifact {
	return ResolveWorkArtifactsWithDigests(allowedRoots, workspace, raw, nil, liveOnly)
}

// ResolveWorkArtifactsWithDigests validates each deliverable and, when a
// completion-time digest was recorded for its relative path, computes an
// honest SHA-256 comparison ("unchanged", "modified", or "missing").
func ResolveWorkArtifactsWithDigests(allowedRoots map[string]bool, workspace string, raw []string, recordedDigests map[string]string, liveOnly bool) []appmodel.WorkArtifact {
	if len(raw) == 0 {
		return nil
	}
	out := make([]appmodel.WorkArtifact, 0, len(raw))
	seen := map[string]bool{}
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		art := ResolveWorkArtifact(allowedRoots, workspace, trimmed, liveOnly)
		relKey := art.RelPath
		if relKey == "" && art.Status == "missing" && workspace != "" {
			if cand, ok := parseArtifactLocalPath(trimmed); ok {
				if filepath.IsAbs(cand) {
					if r, err := filepath.Rel(filepath.Clean(workspace), filepath.Clean(cand)); err == nil && filepath.IsLocal(r) {
						relKey = filepath.ToSlash(r)
					}
				} else if cr := filepath.Clean(cand); filepath.IsLocal(cr) {
					relKey = filepath.ToSlash(cr)
				}
			}
		}
		if recorded := strings.TrimSpace(recordedDigests[relKey]); recorded != "" {
			art.RecordedDigest = recorded
			switch {
			case art.Status == "missing":
				art.Drift = "missing"
			case art.Status == "ready" && art.CurrentDigest != "":
				if art.CurrentDigest == recorded {
					art.Drift = "unchanged"
				} else {
					art.Drift = "modified"
				}
			}
		}
		out = append(out, art)
	}
	return out
}

// CaptureArtifactDigests hashes deliverable files inside an authorized
// workspace at completion time so later Work Inbox reads can detect drift.
func CaptureArtifactDigests(allowedRoots map[string]bool, workspace string, raw []string) map[string]string {
	resolved := ResolveWorkArtifacts(allowedRoots, workspace, raw, true)
	if len(resolved) == 0 {
		return nil
	}
	digests := make(map[string]string, len(resolved))
	for _, art := range resolved {
		if art.Status == "ready" && art.RelPath != "" && art.CurrentDigest != "" {
			digests[art.RelPath] = art.CurrentDigest
		}
	}
	if len(digests) == 0 {
		return nil
	}
	return digests
}

// HasWorkspaceDrift reports true only when verified evidence shows the
// workspace commit or a hashed deliverable changed after the run completed.
func HasWorkspaceDrift(runCommit, curCommit string, deliverables []appmodel.WorkArtifact) bool {
	if runCommit != "" && curCommit != "" && runCommit != curCommit {
		return true
	}
	for _, art := range deliverables {
		if art.Drift == "modified" || art.Drift == "missing" {
			return true
		}
	}
	return false
}

func ResolveWorkArtifact(allowedRoots map[string]bool, workspace, raw string, liveOnly bool) appmodel.WorkArtifact {
	trimmed := strings.TrimSpace(raw)
	art := appmodel.WorkArtifact{
		Label:    artifactDisplayLabel(trimmed),
		Raw:      trimmed,
		Kind:     classifyArtifactKind(trimmed),
		LiveOnly: liveOnly,
	}
	if trimmed == "" || strings.ContainsAny(trimmed, "\\\x00\r\n") {
		art.Status = "outside"
		return art
	}
	candidate, ok := parseArtifactLocalPath(trimmed)
	if !ok {
		art.Status = "outside"
		return art
	}
	art.Label = artifactDisplayLabel(candidate)
	art.Kind = classifyArtifactKind(candidate)

	cleanWS := filepath.Clean(workspace)
	if workspace == "" || !filepath.IsAbs(cleanWS) || filepath.Dir(cleanWS) == cleanWS || !allowedRoots[cleanWS] {
		art.Status = "unauthorized"
		return art
	}

	var rel string
	if filepath.IsAbs(candidate) {
		r, err := filepath.Rel(cleanWS, filepath.Clean(candidate))
		if err != nil || !filepath.IsLocal(r) {
			art.Status = "outside"
			return art
		}
		rel = r
	} else {
		cleanRel := filepath.Clean(candidate)
		if !filepath.IsLocal(cleanRel) {
			art.Status = "outside"
			return art
		}
		rel = cleanRel
	}
	if rel == "." || rel == "" {
		art.Status = "unauthorized"
		return art
	}

	if _, err := projectfiles.ProjectPath(cleanWS, rel); err != nil {
		switch {
		case os.IsNotExist(err):
			art.Status = "missing"
		case os.IsPermission(err):
			art.Status = "unauthorized"
		default:
			art.Status = "outside"
		}
		return art
	}

	root, err := os.OpenRoot(cleanWS)
	if err != nil {
		if os.IsNotExist(err) {
			art.Status = "missing"
		} else {
			art.Status = "unauthorized"
		}
		return art
	}
	defer root.Close()

	info, err := root.Stat(rel)
	if err != nil {
		switch {
		case os.IsNotExist(err):
			art.Status = "missing"
		case os.IsPermission(err):
			art.Status = "unauthorized"
		default:
			art.Status = "outside"
		}
		return art
	}
	if !info.Mode().IsRegular() {
		art.Status = "unauthorized"
		return art
	}
	f, err := root.Open(rel)
	if err != nil {
		switch {
		case os.IsNotExist(err):
			art.Status = "missing"
		case os.IsPermission(err):
			art.Status = "unauthorized"
		default:
			art.Status = "outside"
		}
		return art
	}
	var digest string
	if info.Size() <= maxArtifactHashBytes {
		h := sha256.New()
		if _, copyErr := io.Copy(h, io.LimitReader(f, maxArtifactHashBytes+1)); copyErr == nil {
			digest = hex.EncodeToString(h.Sum(nil))[:12]
		}
	}
	_ = f.Close()

	art.Status = "ready"
	art.Project = cleanWS
	art.RelPath = filepath.ToSlash(rel)
	art.CurrentDigest = digest
	return art
}

func toAutomationArtifacts(items []appmodel.WorkArtifact) []automation.ReportArtifact {
	if len(items) == 0 {
		return nil
	}
	out := make([]automation.ReportArtifact, len(items))
	for i, it := range items {
		out[i] = automation.ReportArtifact{
			Label:    it.Label,
			Raw:      it.Raw,
			RelPath:  it.RelPath,
			Project:  it.Project,
			Kind:     it.Kind,
			Status:   it.Status,
			LiveOnly: it.LiveOnly,
		}
	}
	return out
}

func parseArtifactLocalPath(raw string) (string, bool) {
	stripped := msgfmt.FileLinkLocation.ReplaceAllString(strings.TrimSpace(raw), "")
	if stripped == "" {
		return "", false
	}
	u, err := url.Parse(stripped)
	if err != nil {
		return "", false
	}
	if u.Opaque != "" {
		return "", false
	}
	if u.Scheme != "" {
		if !strings.EqualFold(u.Scheme, "file") {
			return "", false
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", false
		}
		if !filepath.IsAbs(u.Path) {
			return "", false
		}
		return msgfmt.FileLinkLocation.ReplaceAllString(u.Path, ""), true
	}
	if u.Host != "" {
		return "", false
	}
	return msgfmt.FileLinkLocation.ReplaceAllString(u.Path, ""), true
}

func artifactDisplayLabel(raw string) string {
	clean := msgfmt.FileLinkLocation.ReplaceAllString(strings.TrimSpace(raw), "")
	if base := filepath.Base(clean); base != "" && base != "." && base != string(filepath.Separator) {
		return base
	}
	return strings.TrimSpace(raw)
}

func classifyArtifactKind(path string) string {
	ext := strings.ToLower(filepath.Ext(msgfmt.FileLinkLocation.ReplaceAllString(strings.TrimSpace(path), "")))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg":
		return "image"
	case ".md", ".markdown", ".html", ".htm", ".pdf", ".txt", ".json", ".csv", ".log":
		return "report"
	default:
		return "file"
	}
}
