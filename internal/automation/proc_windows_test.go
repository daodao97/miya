//go:build windows

package automation

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestWindowsRunCheckAndBundledRecipes(t *testing.T) {
	ok, out := runCheck(t.TempDir(), `Write-Output "WIN_CHECK_OK"`)
	if !ok || !strings.Contains(out, "WIN_CHECK_OK") {
		t.Fatalf("runCheck failed: ok=%v out=%q", ok, out)
	}

	ok, _ = runCheck(t.TempDir(), `exit 1`)
	if ok {
		t.Fatalf("runCheck expected failure for exit 1")
	}

	for _, tc := range []struct {
		recipe string
		params map[string]string
		want   string
	}{
		{ProbeDiskFree, map[string]string{"BELOW_GB": "9999999"}, "GB free on"},
		{ProbeMemoryFree, map[string]string{"BELOW_GB": "9999999"}, "GB of memory available"},
	} {
		c := Condition{Recipe: tc.recipe, Params: tc.params}
		if err := c.applyRecipe(); err != nil {
			t.Fatalf("%s applyRecipe: %v", tc.recipe, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		outBytes, err := shellCommand(ctx, t.TempDir(), c).CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("%s failed: %v\noutput: %s", tc.recipe, err, string(outBytes))
		}
		if !strings.Contains(string(outBytes), tc.want) {
			t.Fatalf("%s output = %q, want substring %q", tc.recipe, string(outBytes), tc.want)
		}
	}
}
