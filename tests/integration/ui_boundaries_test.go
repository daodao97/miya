package integration

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Keep the surfaces independently replaceable: the executable connects them
// to controllers through Host, and both render through conversation.
func TestUIPackageBoundaries(t *testing.T) {
	for dir, forbidden := range map[string][]string{
		"nsui":              {"controller", "nsmobile"},
		"nsmobile":          {"controller", "nsui"},
		"nschat":            {"controller", "nsui", "nsmobile"},
		"nswidgets":         {"controller", "nsui", "nsmobile", "nschat", "nsrequests"},
		"nsrequests":        {"controller", "nsui", "nsmobile", "nschat"},
		"controller":        {"nsui", "nsmobile", "nschat", "nswidgets", "nsrequests"},
		"chat/composer":     {"nsui", "nsmobile", "nschat", "nswidgets", "nsrequests"},
		"chat/presentation": {"nsui", "nsmobile", "nschat", "nswidgets", "nsrequests"},
		"phone/client":      {"nsui", "nsmobile", "nschat", "nswidgets", "nsrequests"},
		"voiceinput":        {"nsui", "nsmobile", "nschat", "nswidgets", "nsrequests"},
	} {
		count := 0
		err := filepath.WalkDir(filepath.Join("internal", dir), func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return nil
			}
			count++
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				path, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					return err
				}
				switch dir {
				case "chat/composer", "chat/presentation", "phone/client", "voiceinput":
					if strings.HasPrefix(path, "github.com/nsgo-dev/nsgo") || strings.HasPrefix(path, "github.com/egoist/mygo") {
						t.Errorf("%s imports the UI framework %s", file, path)
					}
				}
				for _, blocked := range forbidden {
					prefix := "miya/internal/" + blocked
					if path == prefix || strings.HasPrefix(path, prefix+"/") {
						t.Errorf("%s imports %s across the Host boundary", file, path)
					}
				}
			}
			return nil
		})
		if err != nil || count == 0 {
			t.Fatalf("missing package %s: %v", dir, err)
		}
	}
}

// Retired UI dependencies must stay absent from every integration source,
// including platform-specific files that are not selected on this host.
func TestIntegrationImportsAreIndependentOfMyGo(t *testing.T) {
	files, err := filepath.Glob("tests/integration/*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			name, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			for _, blocked := range []string{"github.com/egoist/mygo", "miya/internal/ui", "miya/internal/mobile", "miya/internal/widgets", "miya/internal/chat/view"} {
				if name == blocked || strings.HasPrefix(name, blocked+"/") {
					t.Errorf("%s imports retired UI %s", path, name)
				}
			}
		}
	}
}
