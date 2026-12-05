package integration

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Scan source imports across all platform files so a helper domain cannot
// silently link a native agent back into either surface.
func TestUITransitiveDependenciesStayProviderNeutral(t *testing.T) {
	visited := map[string]bool{}
	var visit func(string, []string)
	visit = func(pkg string, chain []string) {
		if visited[pkg] {
			return
		}
		visited[pkg] = true
		chain = append(append([]string(nil), chain...), pkg)
		for _, blocked := range []string{"miya/internal/agent/codex", "miya/internal/agent/claude", "miya/internal/agent/pi", "miya/internal/agent/antigravity", "miya/internal/agent/integrations", "miya/internal/controller"} {
			if pkg == blocked || strings.HasPrefix(pkg, blocked+"/") {
				t.Errorf("UI depends on implementation: %s", strings.Join(chain, " -> "))
				return
			}
		}
		if !strings.HasPrefix(pkg, "miya/internal/") {
			return
		}
		dir := strings.TrimPrefix(pkg, "miya/")
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, entry.Name()), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range file.Imports {
				name, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Fatal(err)
				}
				visit(name, chain)
			}
		}
	}
	for _, root := range []string{"miya/internal/ui", "miya/internal/mobile", "miya/internal/chat/view", "miya/internal/widgets", "miya/internal/desktop"} {
		visit(root, nil)
	}
}

func TestSharedDomainPackagesDoNotImportAgentImplementations(t *testing.T) {
	blocked := []string{"miya/internal/agent/codex", "miya/internal/agent/claude", "miya/internal/agent/pi", "miya/internal/agent/antigravity", "miya/internal/agent/integrations", "miya/internal/controller", "miya/internal/ui", "miya/internal/mobile"}
	checkFile := func(path string) {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			name, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range blocked {
				if name == b || strings.HasPrefix(name, b+"/") {
					t.Errorf("%s imports implementation %s", path, name)
				}
			}
		}
	}
	roots := []string{
		"chat/model", "chat/presentation", "chat/text", "chat/subagent",
		"agent/account", "agent/quota", "agent/catalog", "agent/policy",
		"service/server", "service/client", "service/protocol", "service/process", "service/workspaces",
		"project/model", "project/files", "project/git", "project/registry", "project/access",
		"runtime", "approval", "automation", "bot", "checkpoints", "chromecookiesync",
		"desktop", "interaction", "memory/manager", "notification", "selfupdate",
		"statecard", "translate", "voiceinput",
	}
	for _, root := range roots {
		err := filepath.WalkDir(filepath.Join("internal", root), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			checkFile(path)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Core delegation and memory packages stay provider-neutral (only their
	// coordinator/extractor subpackages wire native CLIs).
	for _, dir := range []string{"internal/delegation", "internal/memory"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			if !strings.HasSuffix(path, "_test.go") {
				checkFile(path)
			}
		}
	}
}
