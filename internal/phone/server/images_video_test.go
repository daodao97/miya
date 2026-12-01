package server

import (
	"os"
	"path/filepath"
	"testing"

	"miya/internal/remote"
)

func TestSaveImagesKeepsShortVideos(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	// An MP4's first box, as a phone's clip starts.
	mp4 := append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, make([]byte, 64)...)
	paths, err := SaveImages([]remote.Image{
		{Name: "IMG_0001.MOV", Data: []byte("a QuickTime movie")},
		{Name: "clip", Data: mp4},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, p := range paths {
			os.Remove(p)
		}
	}()
	if len(paths) != 2 || filepath.Ext(paths[0]) != ".mov" || filepath.Ext(paths[1]) != ".mp4" {
		t.Fatalf("saved %q", paths)
	}
	if _, err := SaveImages([]remote.Image{{Name: "notes", Data: []byte("plain text")}}); err == nil {
		t.Fatal("a file neither image nor video was kept")
	}
}
