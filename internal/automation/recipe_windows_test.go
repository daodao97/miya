package automation

import (
	"strings"
	"testing"
)

func TestBundledRecipesIncludeWindowsSupport(t *testing.T) {
	recipes, problems := Recipes()
	if len(problems) != 0 {
		t.Fatalf("bundled recipe problems: %v", problems)
	}
	byName := map[string]Recipe{}
	for _, r := range recipes {
		byName[r.Name] = r
	}
	for _, name := range []string{ProbeDiskFree, ProbeMemoryFree} {
		r, ok := byName[name]
		if !ok {
			t.Fatalf("missing bundled recipe %q", name)
		}
		if strings.TrimSpace(r.WindowsCommand) == "" {
			t.Errorf("recipe %q missing windowsCommand", name)
		}
		if name == ProbeDiskFree {
			found := false
			for _, p := range r.Params {
				if p.Name == "VOLUME" {
					found = true
					if p.WindowsDefault != `C:\` {
						t.Errorf("disk_free VOLUME windowsDefault = %q, want C:\\", p.WindowsDefault)
					}
				}
			}
			if !found {
				t.Errorf("disk_free missing VOLUME param")
			}
		}
	}
}
