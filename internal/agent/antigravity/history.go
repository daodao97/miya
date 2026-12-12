package antigravity

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/appdir"
	"miya/internal/chat/model"
	"miya/internal/fsutil"
	"miya/internal/textutil"
)

func recordPath(id, suffix string) string {
	return recordPathFor("", id, suffix)
}

func recordPathFor(profileID, id, suffix string) string {
	pid := strings.TrimSpace(profileID)
	file := fmt.Sprintf("%x%s", sha256.Sum256([]byte(id)), suffix)
	if pid == "" || pid == profile.LegacyID(catalog.Antigravity) || strings.ContainsAny(pid, `/\`) || strings.Contains(pid, "..") {
		return filepath.Join(appdir.Dir(), "antigravity", file)
	}
	return filepath.Join(appdir.Dir(), "antigravity", "profiles", pid, file)
}

func Visible(id string) bool {
	return VisibleFor("", id)
}

func VisibleFor(profileID, id string) bool {
	_, err := os.Stat(recordPathFor(profileID, id, ".hidden"))
	return errors.Is(err, os.ErrNotExist)
}

func hideSession(id string, deleteHistory bool) error {
	return hideSessionFor("", id, deleteHistory)
}

func hideSessionFor(profileID, id string, deleteHistory bool) error {
	if id == "" {
		return nil
	}
	path := recordPathFor(profileID, id, ".hidden")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	if deleteHistory {
		if err := os.Remove(recordPathFor(profileID, id, ".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func readHistory(id string) ([]model.Message, error) {
	return readHistoryFor("", id)
}

func readHistoryFor(profileID, id string) ([]model.Message, error) {
	path := recordPathFor(profileID, id, ".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var messages []model.Message
	if err := json.Unmarshal(data, &messages); err != nil {
		return nil, err
	}
	upgradeLegacySavedDiffs(messages)
	return messages, nil
}

func saveHistory(id string, messages []model.Message) error {
	return saveHistoryFor("", id, messages)
}

func saveHistoryFor(profileID, id string, messages []model.Message) error {
	if id == "" {
		return nil
	}
	return fsutil.WritePrivateJSON(recordPathFor(profileID, id, ".json"), messages)
}

func (b *Adapter) Open(t model.Thread) {
	if t.HistoryLoaded || t.Loading {
		return
	}
	c := b.host
	snap := c.State()
	cwd, binary := c.ThreadWorkspace(t.ID), snap.Binary
	pid := textutil.FirstNonEmpty(t.ProfileID, snap.ProfileID)
	env := append([]string(nil), snap.Env...)
	c.Update(t.ID, func(t *model.Thread) { t.Loading = true })
	go func() {
		ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
		defer cancel()
		messages, err := HistoryWithEnv(ctx, binary, cwd, pid, t.ServerID, env)
		c.Dispatch(func() {
			current := c.ThreadWithID(t.ID)
			if !current.Loading || current.ServerID != t.ServerID || c.ThreadWorkspace(t.ID) != cwd {
				return
			}
			c.Update(t.ID, func(t *model.Thread) {
				t.Loading = false
				if err != nil {
					t.Status = err.Error()
					return
				}
				for i := range messages {
					messages[i].ID = c.NextID()
				}
				t.Messages = messages
				t.Status = ""
				t.HistoryLoaded, t.Loaded, t.Resumed = true, true, true
			})
			if err == nil {
				c.DrainQueue(t.ID)
			}
		})
	}()
}
