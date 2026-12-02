package antigravity

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"miya/internal/appdir"
	"miya/internal/chat/model"
	"miya/internal/fsutil"
)

func recordPath(id, suffix string) string {
	return filepath.Join(appdir.Dir(), "antigravity", fmt.Sprintf("%x%s", sha256.Sum256([]byte(id)), suffix))
}

func Visible(id string) bool {
	_, err := os.Stat(recordPath(id, ".hidden"))
	return errors.Is(err, os.ErrNotExist)
}

func hideSession(id string, deleteHistory bool) error {
	if id == "" {
		return nil
	}
	path := recordPath(id, ".hidden")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	if deleteHistory {
		if err := os.Remove(recordPath(id, ".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func readHistory(id string) ([]model.Message, error) {
	path := recordPath(id, ".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var messages []model.Message
	err = json.Unmarshal(data, &messages)
	return messages, err
}

func saveHistory(id string, messages []model.Message) error {
	if id == "" {
		return nil
	}
	path := recordPath(id, ".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(messages)
	if err != nil {
		return err
	}
	return fsutil.AtomicWriteFile(path, data)
}

func (b *Adapter) Open(t model.Thread) {
	if t.HistoryLoaded || t.Loading {
		return
	}
	c := b.host
	cwd, binary := c.ThreadWorkspace(t.ID), c.State().Binary
	c.Update(t.ID, func(t *model.Thread) { t.Loading = true })
	go func() {
		ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
		defer cancel()
		messages, err := History(ctx, binary, cwd, t.ServerID)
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
