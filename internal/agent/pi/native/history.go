package pi

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"miya/internal/appdir"
	"miya/internal/chat/model"
	"miya/internal/fsutil"
)

// Record is Miya's copy of a pi conversation: the session file pi resumes
// from and the conversation as Miya shows it.
type Record struct {
	SessionFile string       `json:"sessionFile"`
	Thread      model.Thread `json:"thread"`
}

func RecordDirFor(profileID string) string {
	dir := appdir.File("quickgui-pi")
	if dir == "" {
		return ""
	}
	pid := strings.TrimSpace(profileID)
	if pid == "" || pid == "pi-default" {
		return dir
	}
	if filepath.Base(pid) != pid || strings.Contains(pid, "..") || strings.ContainsAny(pid, `/\`) {
		return ""
	}
	return filepath.Join(dir, "profiles", pid)
}

func HistoryPath(id string) string {
	return HistoryPathFor("", id)
}

// HistoryPathFor returns the record path for a pi conversation under
// profileID. Empty or legacy profileID keeps the original path; non-legacy
// profiles store under an isolated per-profile subdirectory so identical
// session IDs across profiles never collide.
func HistoryPathFor(profileID, id string) string {
	if id == "" || filepath.Base(id) != id {
		return ""
	}
	dir := RecordDirFor(profileID)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, id+".json")
}

func hiddenPathFor(profileID, id string) string {
	if id == "" || filepath.Base(id) != id {
		return ""
	}
	dir := RecordDirFor(profileID)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, id+".hidden")
}

func VisibleFor(profileID, id string) bool {
	p := hiddenPathFor(profileID, id)
	if p == "" {
		return true
	}
	_, err := os.Stat(p)
	return errors.Is(err, os.ErrNotExist)
}

func HideSessionFor(profileID, id string) {
	p := hiddenPathFor(profileID, id)
	if p == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(p), 0o700) == nil {
		_ = os.WriteFile(p, nil, 0o600)
	}
}

func ListRecordsFor(profileID string) []Record {
	dir := RecordDirFor(profileID)
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Record
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var r Record
		if json.Unmarshal(data, &r) != nil || r.Thread.ServerID == "" {
			continue
		}
		if !VisibleFor(profileID, r.Thread.ServerID) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func LoadRecord(id string) (Record, error) {
	return LoadRecordFor("", id)
}

func LoadRecordFor(profileID, id string) (Record, error) {
	var r Record
	data, err := os.ReadFile(HistoryPathFor(profileID, id))
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
	return r, err
}

// SaveRecord replaces the record atomically. A conversation's session file
// survives saves that do not know it, and its messages survive saves of a
// conversation whose history is not loaded.
func SaveRecord(t model.Thread, sessionFile string) {
	SaveRecordFor(t.ProfileID, t, sessionFile)
}

func SaveRecordFor(profileID string, t model.Thread, sessionFile string) {
	p := HistoryPathFor(profileID, t.ServerID)
	if p == "" {
		return
	}
	if sessionFile == "" || (!t.HistoryLoaded && len(t.Messages) == 0) {
		if old, err := LoadRecordFor(profileID, t.ServerID); err == nil {
			if sessionFile == "" {
				sessionFile = old.SessionFile
			}
			// A conversation whose history was never loaded, such as one
			// suspended from the list, must not erase the saved messages.
			if !t.HistoryLoaded && len(t.Messages) == 0 {
				t.Messages = old.Thread.Messages
			}
		}
	}
	_ = fsutil.WritePrivateJSON(p, Record{SessionFile: sessionFile, Thread: t})
}

func RemoveRecord(id string) {
	RemoveRecordFor("", id)
}

func RemoveRecordFor(profileID, id string) {
	if p := HistoryPathFor(profileID, id); p != "" {
		_ = os.Remove(p)
	}
}
