package history

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"miya/internal/appdir"
	"miya/internal/chat/model"
	"miya/internal/fsutil"
)

// The project computer owns paired history. There is no persistent CLI
// session on the other computer to resume. Keep bodies out of the sidebar.
func pairedPath(t model.Thread) string {
	key := sha256.Sum256([]byte(t.ServerID + "\x00" + t.AgentDevice.ID + "\x00" + t.AgentDevice.ProfileID))
	return filepath.Join(appdir.Dir(), "paired-chats", hex.EncodeToString(key[:])+".json")
}

type pairedHistory struct {
	Messages   []model.Message `json:"messages"`
	InProgress bool            `json:"inProgress,omitempty"`
}

func SavePaired(t model.Thread) error {
	if t.ServerID == "" || t.AgentDevice.ID == "" || !t.HistoryLoaded {
		return errors.New("Missing paired conversation")
	}
	return fsutil.WritePrivateJSON(pairedPath(t), pairedHistory{t.Messages, t.Busy})
}

func LoadPaired(t model.Thread) ([]model.Message, bool, error) {
	data, err := os.ReadFile(pairedPath(t))
	if err != nil {
		return nil, false, err
	}
	var h pairedHistory
	if err := json.Unmarshal(data, &h); err != nil {
		return nil, false, err
	}
	if len(h.Messages) == 0 {
		return nil, false, errors.New("Empty paired history")
	}
	return h.Messages, h.InProgress, nil
}

func DeletePaired(t model.Thread) error {
	err := os.Remove(pairedPath(t))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
