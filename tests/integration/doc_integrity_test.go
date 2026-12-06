package integration

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDocsAndCodeDocLinksExist(t *testing.T) {
	mdLinkRe := regexp.MustCompile(`\[[^\]]+\]\(([^)#]+)`)
	codePathRe := regexp.MustCompile("`([a-zA-Z0-9_.-]+(?:/[a-zA-Z0-9_.*-]+)+)`")
	docRefRe := regexp.MustCompile(`docs/[a-zA-Z0-9._-]+\.md`)

	repoPrefixes := []string{"internal/", "tests/", "scripts/", "docs/", "locales/", ".github/", "assets/"}

	var mdFiles []string
	for _, rootDoc := range []string{"AGENTS.md", "CLAUDE.md", "README.md"} {
		if _, err := os.Stat(rootDoc); err == nil {
			mdFiles = append(mdFiles, rootDoc)
		}
	}
	if entries, err := os.ReadDir("docs"); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
				mdFiles = append(mdFiles, filepath.Join("docs", e.Name()))
			}
		}
	}

	for _, md := range mdFiles {
		data, err := os.ReadFile(md)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		for _, line := range strings.Split(text, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "@") && strings.HasSuffix(trimmed, ".md") && !strings.ContainsAny(trimmed, " \t") {
				target := filepath.Join(filepath.Dir(md), strings.TrimPrefix(trimmed, "@"))
				if _, err := os.Stat(target); err != nil {
					t.Errorf("%s: broken include %q", md, trimmed)
				}
			}
		}
		for _, m := range mdLinkRe.FindAllStringSubmatch(text, -1) {
			target := strings.TrimSpace(m[1])
			if target == "" || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			resolved := filepath.Join(filepath.Dir(md), target)
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s: broken markdown link %q", md, target)
			}
		}
		for _, m := range codePathRe.FindAllStringSubmatch(text, -1) {
			ref := m[1]
			hasPrefix := false
			for _, pref := range repoPrefixes {
				if strings.HasPrefix(ref, pref) {
					hasPrefix = true
					break
				}
			}
			if !hasPrefix {
				continue
			}
			if strings.Contains(ref, "*") {
				matches, _ := filepath.Glob(ref)
				if len(matches) == 0 {
					t.Errorf("%s: backtick path glob matches nothing: %q", md, ref)
				}
			} else if _, err := os.Stat(ref); err != nil {
				t.Errorf("%s: backtick path does not exist: %q", md, ref)
			}
		}
	}

	err := filepath.WalkDir("internal", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, ref := range docRefRe.FindAllString(string(data), -1) {
			if _, err := os.Stat(ref); err != nil {
				t.Errorf("%s: stale doc reference %q", path, ref)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestServerBuildPackagesServerDoc(t *testing.T) {
	script, err := os.ReadFile("scripts/build-server.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "docs/server.md") {
		t.Fatal("scripts/build-server.sh no longer references docs/server.md; update this check if packaging changed")
	}
	if _, err := os.Stat("docs/server.md"); err != nil {
		t.Fatalf("docs/server.md is packaged into server releases by scripts/build-server.sh but is missing: %v", err)
	}
}

func TestRootInstructionsStayConciseAndDocsAreLinked(t *testing.T) {
	if info, err := os.Stat("AGENTS.md"); err == nil && info.Size() > 1024 {
		t.Errorf("AGENTS.md is %d bytes (limit 1024); move enforceable rules into tests/lints instead of growing root instructions", info.Size())
	}
	if info, err := os.Stat("CLAUDE.md"); err == nil && info.Size() > 64 {
		t.Errorf("CLAUDE.md is %d bytes (limit 64); keep it as an @AGENTS.md pointer", info.Size())
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	agents, _ := os.ReadFile("AGENTS.md")
	indexText := string(readme) + "\n" + string(agents)
	entries, err := os.ReadDir("docs")
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		rel := "docs/" + e.Name()
		if !strings.Contains(indexText, rel) {
			t.Errorf("orphaned doc %s is not linked from README.md or AGENTS.md", rel)
		}
	}
}
