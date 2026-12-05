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
		"ui":         {"controller", "mobile"},
		"mobile":     {"controller", "ui"},
		"chat/view":  {"controller", "ui", "mobile"},
		"controller": {"ui", "mobile", "chat/view", "widgets"},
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
