package fsutil

import (
	"compress/gzip"
	"encoding/json"
	"os"
)

func ReadGzipJSON(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer z.Close()
	return json.NewDecoder(z).Decode(v)
}

// WriteGzipJSON replaces path atomically: a process ended midway leaves the
// old file, never half of one.
func WriteGzipJSON(path string, v any) error {
	return writeAtomic(path, ".tmp-*", 0, true, false, func(tmp *os.File) error {
		z, _ := gzip.NewWriterLevel(tmp, gzip.BestSpeed)
		err := json.NewEncoder(z).Encode(v)
		if cerr := z.Close(); err == nil {
			err = cerr
		}
		return err
	})
}
