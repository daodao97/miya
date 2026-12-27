package transcript

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
)

// AppendAITitle names the session at path as Claude Code names its own
// interactive sessions: a line of type ai-title at the end. Summarize, the
// conversation list and Claude Code's own --resume read it; a name the
// person gave (custom-title) still comes first.
func AppendAITitle(path, sessionID, title string) error {
	title = strings.Join(strings.Fields(title), " ")
	if path == "" || sessionID == "" || title == "" {
		return errors.New("Nothing to name the session with")
	}
	line, err := json.Marshal(struct {
		Type      string `json:"type"`
		AITitle   string `json:"aiTitle"`
		SessionID string `json:"sessionId"`
	}{"ai-title", title, sessionID})
	if err != nil {
		return err
	}
	// Only an existing session is named: O_CREATE would leave a session
	// of one line when the file moved away.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	// One write of a whole line: Claude Code appends to the same file, and
	// appends of a line each do not interleave.
	_, err = f.Write(append(line, '\n'))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}
