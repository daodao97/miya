package transcript

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	claude "miya/internal/agent/claude/native"
	"miya/internal/appdir"
	"miya/internal/fsutil"
)

// forkClaudeSessionBefore writes the active branch of a session before its
// prompt-th user prompt (from 0) as a new session beside it, with new IDs,
// and returns the new session's ID.
func ForkBefore(path string, prompt int) (string, error) {
	return ForkBeforeMessage(path, prompt, "")
}

// ForkBeforeMessage checks the native UUID when available. A stale ordinal
// must not silently select a later prompt from another active branch.
func ForkBeforeMessage(path string, prompt int, uuid string) (string, error) {
	return forkAt(path, prompt, false, uuid)
}

// ForkThrough writes the active branch of a session keeping the first
// promptCount user turns (inclusive, or the entire active branch when
// promptCount <= 0 or >= total user turns) as a new session beside it, leaving
// the original session intact.
func ForkThrough(path string, promptCount int) (string, error) {
	return forkAt(path, promptCount, true, "")
}

func forkAt(path string, prompt int, allowWhole bool, uuid string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	type line struct {
		e   Entry
		raw []byte
	}
	var entries []line
	for _, l := range bytes.Split(data, []byte("\n")) {
		var e Entry
		if json.Unmarshal(l, &e) != nil || e.UUID == "" || e.IsSidechain {
			continue
		}
		switch e.Type {
		case "user", "assistant", "system", "attachment", "progress":
		default:
			continue
		}
		entries = append(entries, line{e, l})
	}
	byUUID := make(map[string]int, len(entries))
	for i, l := range entries {
		byUUID[l.e.UUID] = i
	}
	var chain []line
	seen := map[string]bool{}
	for i := len(entries) - 1; i >= 0; {
		l := entries[i]
		if seen[l.e.UUID] {
			break
		}
		seen[l.e.UUID] = true
		chain = append(chain, l)
		parent, ok := byUUID[l.e.ParentUUID]
		if !ok {
			break
		}
		i = parent
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	cut, n := -1, 0
	if allowWhole && prompt <= 0 {
		cut = len(chain)
	} else {
		for i, l := range chain {
			if l.e.Type != "user" || l.e.IsMeta {
				continue
			}
			var m struct {
				Content json.RawMessage `json:"content"`
			}
			_ = json.Unmarshal(l.e.Message, &m)
			blocks := Blocks(m.Content)
			result := false
			for _, b := range blocks {
				result = result || b.Type == "tool_result"
				if b.Type == "text" {
					_, notification := claude.TaskNotification(b.Text)
					result = result || notification
				}
			}
			if result || VisibleText(blocks) == "" && !HasImage(blocks) {
				continue
			}
			if n == prompt {
				if uuid == "" || l.e.UUID == uuid {
					cut = i
				}
				break
			}
			n++
		}
		if cut < 0 && allowWhole && len(chain) > 0 {
			cut = len(chain)
		}
	}
	if cut <= 0 {
		return "", errors.New("This message was not found in Claude Code conversation history")
	}
	id := claude.NewSessionID()
	var out bytes.Buffer
	var parent any
	for _, l := range chain[:cut] {
		if l.e.Type == "progress" {
			continue
		}
		var raw map[string]any
		if err := json.Unmarshal(l.raw, &raw); err != nil {
			continue
		}
		uuid := claude.NewSessionID()
		raw["uuid"], raw["parentUuid"], raw["sessionId"], raw["isSidechain"] = uuid, parent, id, false
		if _, ok := raw["session_id"]; ok {
			raw["session_id"] = id
		}
		delete(raw, "logicalParentUuid")
		b, err := json.Marshal(raw)
		if err != nil {
			return "", err
		}
		out.Write(b)
		out.WriteByte('\n')
		parent = uuid
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(path), id+".jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(out.Bytes()); err != nil {
		f.Close()
		return "", err
	}
	return id, f.Close()
}

// Sessions replaced by a rewind are kept by Claude Code but not listed.
var supersededMu sync.Mutex

func SupersededPathIn(configDir string) string {
	dir := appdir.File("quickgui-claude")
	if dir == "" {
		return ""
	}
	if trimmed := strings.TrimSpace(configDir); trimmed != "" {
		clean := filepath.Clean(trimmed)
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			clean = filepath.Clean(resolved)
		}
		sum := sha256.Sum256([]byte(clean))
		return filepath.Join(dir, "superseded-"+hex.EncodeToString(sum[:6])+".json")
	}
	return filepath.Join(dir, "superseded.json")
}

func SupersededPath() string {
	return SupersededPathIn("")
}

func LoadSupersededIn(configDir string) map[string]bool {
	supersededMu.Lock()
	defer supersededMu.Unlock()
	out := map[string]bool{}
	path := SupersededPathIn(configDir)
	if path == "" {
		return out
	}
	if data, err := os.ReadFile(path); err == nil {
		var part map[string]bool
		if json.Unmarshal(data, &part) == nil {
			for k, v := range part {
				if v {
					out[k] = true
				}
			}
		}
	}
	return out
}

func LoadSuperseded() map[string]bool {
	return LoadSupersededIn("")
}

func MarkSupersededIn(configDir, id string) {
	if id == "" {
		return
	}
	path := SupersededPathIn(configDir)
	if path == "" {
		return
	}
	supersededMu.Lock()
	defer supersededMu.Unlock()
	set := map[string]bool{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &set)
	}
	set[id] = true
	data, err := json.Marshal(set)
	if err != nil {
		return
	}
	_ = fsutil.WritePrivateFileIfChanged(path, data)
}

func MarkSuperseded(id string) {
	MarkSupersededIn("", id)
}
