// Package fsutil holds file writing helpers shared across Miya.
package fsutil

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
)

func writeAtomic(path, pattern string, mode os.FileMode, mkdir, sync bool, write func(*os.File) error) error {
	dir := filepath.Dir(path)
	if mkdir {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if mode != 0 {
		if err := tmp.Chmod(mode); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := write(tmp); err != nil {
		tmp.Close()
		return err
	}
	if sync {
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func writeBytes(data []byte) func(*os.File) error {
	return func(f *os.File) error {
		_, err := f.Write(data)
		return err
	}
}

// WriteFileAtomic writes path through a temporary file in the same
// directory and renames it into place, keeping an existing file's mode.
func WriteFileAtomic(path string, write func(f *os.File) error) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	return writeAtomic(path, "."+filepath.Base(path)+".*", mode, false, false, write)
}

// WritePrivateFile writes data to path through a temporary file created
// with owner-only permissions (0600), creating parent directories (0700) as needed.
func WritePrivateFile(path string, data []byte) error {
	return writeAtomic(path, ".miya-private-*", 0o600, true, false, writeBytes(data))
}

// WritePrivateFileSync is like WritePrivateFile, flushing the file to disk before renaming.
func WritePrivateFileSync(path string, data []byte) error {
	return writeAtomic(path, ".miya-private-*", 0o600, true, true, writeBytes(data))
}

// WritePrivateFileIfChanged writes data via WritePrivateFile only when path does
// not already contain the exact same bytes.
func WritePrivateFileIfChanged(path string, data []byte) error {
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return nil
	}
	return WritePrivateFile(path, data)
}

// WritePrivateJSON marshals v as compact JSON and writes it with WritePrivateFile.
func WritePrivateJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WritePrivateFile(path, data)
}

// WritePrivateJSONIndent marshals v as indented JSON and writes it with WritePrivateFile.
func WritePrivateJSONIndent(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WritePrivateFile(path, data)
}
