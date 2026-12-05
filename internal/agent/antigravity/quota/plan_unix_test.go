//go:build (darwin && !ios) || (linux && !android)

package quota

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestProviderReadsStatusLinePlan(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "agy")
	script := `#!/bin/sh
case "$1" in
  -p)
    cat <<'EOF_USAGE'
` + usageReply(geminiGroup) + `
EOF_USAGE
    ;;
  --settings)
    [ -t 0 ] && [ -t 1 ] || exit 2
    printf '%s\n' '{"plan_tier":"Google AI Pro"}' > status.json
    ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	r, err := (Provider{}).Read(context.Background())
	if err != nil || len(r.Windows) != 2 || r.Plan != "Google AI Pro" {
		t.Fatalf("reading = %+v, err = %v", r, err)
	}
}
