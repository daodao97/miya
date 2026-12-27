package pi

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	pinative "miya/internal/agent/pi/native"
	msgfmt "miya/internal/chat/presentation"
	chattext "miya/internal/chat/text"
	"miya/internal/memory"
)

// Session is a discovered pi conversation on disk, combined with Miya's
// saved record when one exists.
type Session struct {
	ID               string
	Title            string
	Cwd              string
	Path             string
	UpdatedAt        time.Time
	LaunchModel      string
	LaunchEffort     string
	PermissionPolicy string

	Automation          string
	AutomationUserReply bool
}

// ConfigDirFor resolves pi's agent directory: explicit profile override,
// PI_CODING_AGENT_DIR, or ~/.pi/agent.
func ConfigDirFor(overrideDir string) string {
	if dir := strings.TrimSpace(overrideDir); dir != "" {
		return dir
	}
	if dir := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

func encodeProjectDir(cwd string) string {
	trimmed := strings.TrimLeft(cwd, `/\`)
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-")
	return "--" + replacer.Replace(trimmed) + "--"
}

type sessionHeader struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
}

func readSessionHeader(path string) (sessionHeader, bool) {
	f, err := os.Open(path)
	if err != nil {
		return sessionHeader{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	if !sc.Scan() {
		return sessionHeader{}, false
	}
	var h sessionHeader
	if json.Unmarshal(sc.Bytes(), &h) != nil || h.Type != "session" || h.ID == "" {
		return sessionHeader{}, false
	}
	return h, true
}

type sessionScanEntry struct {
	Type      string           `json:"type"`
	Name      string           `json:"name"`
	Timestamp string           `json:"timestamp"`
	Message   pinative.Message `json:"message"`
}

func parseSessionTimestamp(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}

func summarizeSessionFile(path string, hdr sessionHeader) (title string, updatedAt time.Time, hasMessages bool) {
	if info, err := os.Stat(path); err == nil {
		updatedAt = info.ModTime()
	}
	if ts := parseSessionTimestamp(hdr.Timestamp); ts.After(updatedAt) {
		updatedAt = ts
	}
	f, err := os.Open(path)
	if err != nil {
		return "", updatedAt, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 256<<10), 16<<20)
	var firstPrompt, customName string
	for sc.Scan() {
		var e sessionScanEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if ts := parseSessionTimestamp(e.Timestamp); ts.After(updatedAt) {
			updatedAt = ts
		}
		switch e.Type {
		case "session_info":
			if name := strings.TrimSpace(e.Name); name != "" {
				customName = name
			}
		case "message":
			if e.Message.Timestamp > 0 {
				if mt := time.UnixMilli(e.Message.Timestamp); mt.After(updatedAt) {
					updatedAt = mt
				}
			}
			switch e.Message.Role {
			case "user":
				hasMessages = true
				if firstPrompt == "" {
					if text := strings.TrimSpace(memory.StripLegacyContact(memory.StripContext(pinative.Text(e.Message.Blocks())))); text != "" {
						firstPrompt = chattext.PromptTitle(text)
					}
				}
			case "assistant":
				hasMessages = true
			}
		}
	}
	title = msgfmt.ConversationTitle(customName, firstPrompt, "")
	return title, updatedAt, hasMessages
}

// ListSessions discovers pi sessions belonging to projects (or all projects
// when projects is empty) under profileID and configDir.
func ListSessions(profileID, configDir string, projects []string) []Session {
	wanted := map[string]string{}
	byEncoded := map[string]string{}
	for _, p := range projects {
		if strings.TrimSpace(p) == "" {
			continue
		}
		clean := filepath.Clean(p)
		wanted[clean] = clean
		byEncoded[encodeProjectDir(clean)] = clean
		if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
			rc := filepath.Clean(resolved)
			wanted[rc] = clean
			byEncoded[encodeProjectDir(rc)] = clean
		}
	}
	matchProject := func(cwd string) (string, bool) {
		if cwd == "" {
			return "", false
		}
		clean := filepath.Clean(cwd)
		if len(wanted) == 0 {
			return clean, true
		}
		if p, ok := wanted[clean]; ok {
			return p, true
		}
		if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
			if p, ok := wanted[filepath.Clean(resolved)]; ok {
				return p, true
			}
		}
		return "", false
	}

	recordsByID := map[string]pinative.Record{}
	for _, rec := range pinative.ListRecordsFor(profileID) {
		recordsByID[rec.Thread.ServerID] = rec
	}

	found := map[string]Session{}
	mergeFound := func(s Session) {
		if prev, ok := found[s.ID]; ok {
			if prev.UpdatedAt.After(s.UpdatedAt) {
				if prev.Title == "" {
					prev.Title = s.Title
				}
				found[s.ID] = prev
				return
			}
		}
		found[s.ID] = s
	}

	pid := strings.TrimSpace(profileID)
	scanNative := strings.TrimSpace(configDir) != "" || pid == "" || pid == "pi-default"
	sessionsRoot := ""
	if scanNative {
		sessionsRoot = filepath.Join(ConfigDirFor(configDir), "sessions")
	}
	if sessionsRoot != "" {
		if dirs, err := os.ReadDir(sessionsRoot); err == nil {
		for _, dirEntry := range dirs {
			if !dirEntry.IsDir() {
				continue
			}
			subdir := filepath.Join(sessionsRoot, dirEntry.Name())
			files, err := os.ReadDir(subdir)
			if err != nil {
				continue
			}
			for _, file := range files {
				if file.IsDir() || !strings.HasSuffix(file.Name(), ".jsonl") {
					continue
				}
				fullPath := filepath.Join(subdir, file.Name())
				hdr, ok := readSessionHeader(fullPath)
				if !ok || !pinative.VisibleFor(profileID, hdr.ID) {
					continue
				}
				projectPath, ok := matchProject(hdr.Cwd)
				if !ok {
					continue
				}
				rec, hasRec := recordsByID[hdr.ID]
				title, updatedAt, hasMessages := summarizeSessionFile(fullPath, hdr)
				if !hasMessages && !hasRec {
					continue
				}
				sess := Session{
					ID:        hdr.ID,
					Title:     title,
					Cwd:       projectPath,
					Path:      fullPath,
					UpdatedAt: updatedAt,
				}
				if hasRec {
					applyRecordMetadata(&sess, rec)
				}
				if sess.Title == "" {
					sess.Title = "Pi"
				}
				mergeFound(sess)
			}
		}
		}
	}

	// Include Miya records whose native session file is elsewhere or gone.
	for id, rec := range recordsByID {
		if _, ok := found[id]; ok {
			continue
		}
		if !pinative.VisibleFor(profileID, id) {
			continue
		}
		var projectPath string
		if rec.SessionFile != "" {
			if hdr, ok := readSessionHeader(rec.SessionFile); ok {
				if p, matched := matchProject(hdr.Cwd); matched {
					projectPath = p
				}
			}
			if projectPath == "" {
				encoded := filepath.Base(filepath.Dir(rec.SessionFile))
				if p, ok := byEncoded[encoded]; ok {
					projectPath = p
				}
			}
		}
		if projectPath == "" {
			continue
		}
		if len(rec.Thread.Messages) == 0 && rec.Thread.Title == "" {
			continue
		}
		sess := Session{
			ID:   id,
			Cwd:  projectPath,
			Path: rec.SessionFile,
		}
		applyRecordMetadata(&sess, rec)
		if sess.UpdatedAt.IsZero() {
			if info, err := os.Stat(pinative.HistoryPathFor(profileID, id)); err == nil {
				sess.UpdatedAt = info.ModTime()
			}
		}
		if sess.Title == "" {
			sess.Title = "Pi"
		}
		mergeFound(sess)
	}

	out := make([]Session, 0, len(found))
	for _, s := range found {
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func applyRecordMetadata(sess *Session, rec pinative.Record) {
	if t := strings.TrimSpace(rec.Thread.Title); t != "" {
		sess.Title = t
	}
	if rec.Thread.LastActivityAt > 0 {
		if rt := time.UnixMilli(rec.Thread.LastActivityAt); rt.After(sess.UpdatedAt) {
			sess.UpdatedAt = rt
		}
	}
	if rec.Thread.LaunchModel != "" {
		sess.LaunchModel = rec.Thread.LaunchModel
	}
	if rec.Thread.LaunchEffort != "" {
		sess.LaunchEffort = rec.Thread.LaunchEffort
	}
	if rec.Thread.PermissionPolicy != "" {
		sess.PermissionPolicy = rec.Thread.PermissionPolicy
	}
	if rec.Thread.Automation != "" {
		sess.Automation = rec.Thread.Automation
		sess.AutomationUserReply = rec.Thread.AutomationUserReply
	}
}

// findSessionFileFor isolates non-legacy profiles so they never fall back to
// the legacy ~/.pi/agent directory when no profile configDir is set.
func findSessionFileFor(profileID, configDir, cwd, sessionID string) string {
	pid := strings.TrimSpace(profileID)
	if strings.TrimSpace(configDir) == "" && pid != "" && pid != "pi-default" {
		return ""
	}
	return FindSessionFile(configDir, cwd, sessionID)
}

// FindSessionFile locates a native pi session file by sessionID under
// configDir (checking cwd's encoded directory first).
func FindSessionFile(configDir, cwd, sessionID string) string {
	if sessionID == "" || filepath.Base(sessionID) != sessionID {
		return ""
	}
	root := filepath.Join(ConfigDirFor(configDir), "sessions")
	suffix := "_" + sessionID + ".jsonl"
	searchDir := func(dir string) string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return ""
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), suffix) {
				continue
			}
			full := filepath.Join(dir, e.Name())
			if hdr, ok := readSessionHeader(full); ok && hdr.ID == sessionID {
				return full
			}
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") || strings.HasSuffix(e.Name(), suffix) {
				continue
			}
			full := filepath.Join(dir, e.Name())
			if hdr, ok := readSessionHeader(full); ok && hdr.ID == sessionID {
				return full
			}
		}
		return ""
	}
	if cwd != "" {
		if p := searchDir(filepath.Join(root, encodeProjectDir(filepath.Clean(cwd)))); p != "" {
			return p
		}
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		if p := searchDir(filepath.Join(root, d.Name())); p != "" {
			return p
		}
	}
	return ""
}
