package integration

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func TestMessageImageContextMenuCopiesPixels(t *testing.T) {
	for _, kind := range []string{"markdown PNG", "markdown JPEG", "attachment"} {
		t.Run(kind, func(t *testing.T) {
			app, _ := testApp(t)
			pixels := image.NewRGBA(image.Rect(0, 0, 17, 9))
			for y := range 9 {
				for x := range 17 {
					pixels.SetRGBA(x, y, color.RGBA{R: 210, G: 90, B: 40, A: 255})
				}
			}
			var encoded bytes.Buffer
			var path string
			if kind == "markdown JPEG" {
				path = filepath.Join(t.TempDir(), "diagram.jpg")
				if err := jpeg.Encode(&encoded, pixels, nil); err != nil {
					t.Fatal(err)
				}
			} else {
				path = filepath.Join(t.TempDir(), "diagram.png")
				if err := png.Encode(&encoded, pixels); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, encoded.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			source := filepath.ToSlash(path)
			message := model.Message{ID: 22, Role: "assistant", Content: "Here is the diagram.\n\n![Source diagram](<" + source + ">)"}
			label := "Source diagram"
			if kind == "attachment" {
				message.Role, message.Content, message.Images = "user", "Here is the attachment.", []string{source}
				label = "Image preview"
			}
			tt := ui.NewTester(func() { app.MessageView(message, false) }, 600, 320)
			deadline := time.Now().Add(2 * time.Second)
			for {
				tt.Frame()
				if box, ok := tt.Find(label); ok {
					point := box.Center()
					if tt.Image().RGBAAt(int(point.X), int(point.Y)).R > 180 &&
						tt.Image().RGBAAt(int(point.X), int(point.Y)).G < 120 {
						break
					}
				}
				if time.Now().After(deadline) {
					t.Fatalf("picture did not render: %q", tt.Texts())
				}
				time.Sleep(time.Millisecond)
			}
			if err := tt.RightClick(label); err != nil {
				t.Fatal(err)
			}
			if err := tt.ChooseMenuItem("Copy image"); err != nil {
				t.Fatal(err)
			}
			deadline = time.Now().Add(2 * time.Second)
			for {
				tt.Frame()
				data, err := tt.ClipboardData().Read(transfer.PNG)
				if err == nil {
					result, err := png.Decode(bytes.NewReader(data))
					if err != nil || result.Bounds() != pixels.Bounds() {
						t.Fatalf("clipboard image lost its original dimensions: %v", err)
					}
					if kind != "markdown JPEG" && !bytes.Equal(data, encoded.Bytes()) {
						t.Fatal("copy replaced the original PNG with a rendered thumbnail")
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("Copy image did not write PNG data")
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}
