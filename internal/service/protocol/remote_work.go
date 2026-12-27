package protocol

import (
	"errors"
	"strings"
	"time"
)

const RemoteWorkRunOp = "remoteWorkRun"
const RemoteWorkRunTimeout = 10 * time.Minute

type RemoteWorkRun struct {
	Project string   `json:"project"`
	Path    string   `json:"path,omitempty"`
	Argv    []string `json:"argv"`
}

type RemoteWorkOutput struct {
	Output    string `json:"output"`
	ExitCode  int    `json:"exit_code"`
	Truncated bool   `json:"truncated,omitempty"`
}

func (r RemoteWorkRun) ValidateCommand() error {
	if len(r.Argv) == 0 || len(r.Argv) > 128 || strings.TrimSpace(r.Argv[0]) == "" {
		return errors.New("Supply an executable and up to 127 arguments")
	}
	size := 0
	for _, arg := range r.Argv {
		size += len(arg)
		if size > 8192 || strings.ContainsRune(arg, 0) {
			return errors.New("Invalid remote command arguments or command exceeds 8192 bytes")
		}
	}
	return nil
}
