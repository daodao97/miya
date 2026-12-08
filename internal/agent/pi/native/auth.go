package pi

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"miya/internal/agent/cli"
	"miya/internal/processenv"
)

// Pi's model listing includes the providers available with the configured
// credentials, including native auth, environment keys and custom models.
func HasAvailableModels(ctx context.Context, binary string, args, env []string) bool {
	args = append(slices.Clone(args), "--no-extensions", "--list-models")
	cmd := processenv.CommandContext(ctx, binary, args...)
	cmd.Dir, cmd.Stderr = os.TempDir(), io.Discard
	cmd.Env = processenv.Environ(binary, append(slices.Clone(env), "PI_OFFLINE=1")...)
	cmd.WaitDelay = time.Second
	cli.IsolateReader(cmd)
	processenv.Prepare(cmd)
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	scan := bufio.NewScanner(bytes.NewReader(out))
	inTable := false
	for scan.Scan() {
		fields := strings.Fields(scan.Text())
		if len(fields) < 2 {
			continue
		}
		if inTable {
			return true
		}
		inTable = fields[0] == "provider" && fields[1] == "model"
	}
	return false
}
