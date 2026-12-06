package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWritePrivateFileAndJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "data.json")
	if err := WritePrivateJSON(path, map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %o, want 0600", got)
	}
	if err := WritePrivateFileIfChanged(path, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := WritePrivateFileSync(path, []byte(`{"a":2}`)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != `{"a":2}` {
		t.Fatalf("got %q, err %v", got, err)
	}
}
