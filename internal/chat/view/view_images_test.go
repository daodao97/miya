package view

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
)

func TestMessageImagePreview(t *testing.T) {
	img, err := ui.ParseSVG([]byte(`<svg width="160" height="80" viewBox="0 0 160 80"><rect width="160" height="80" fill="#ff0000"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		width float32
	}{
		{"desktop", 744},
		{"phone", 320},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newSnapshotHost(model.Thread{ID: 1, Messages: []model.Message{
				{ID: 1, Role: "user", Content: "Sent an image", Images: []string{"sent.png"}},
			}})
			v := NewConversationView(host)
			v.Mobile = tc.name == "phone"
			v.ImagePreview = func(string) func() ui.ImageSource { return func() ui.ImageSource { return img } }
			showConversation := ui.NewSignal(true)
			const height = 480
			tt := ui.NewTester(func() {
				ui.Show(showConversation, func() {
					v.MessageList(host.ViewThread)
				})
			}, tc.width, height)
			if v.Mobile {
				tt.SetExtendIntoSafeArea(true)
				tt.SetInsets(48, 0, 34, 0)
			}

			open := func() {
				t.Helper()
				if err := tt.Click(tr("Image preview")); err != nil {
					t.Fatal(err)
				}
				if _, ok := tt.Find(tr("Close")); !ok {
					t.Fatal("image dialog did not open")
				}
				// The dialog comes in with DialogMotion: not at once, and
				// settled once its spring has.
				if got := tt.Image().RGBAAt(int(tc.width)/2, height/2); got == (color.RGBA{R: 255, A: 255}) {
					t.Fatalf("dialog showed at once, without its motion: %v", got)
				}
				tt.Advance(time.Second)
				if got := tt.Image().RGBAAt(int(tc.width)/2, height/2); got != (color.RGBA{R: 255, A: 255}) {
					t.Fatalf("dialog center did not show the sent image: %v", got)
				}
			}
			assertClosed := func() {
				t.Helper()
				if _, ok := tt.Find(tr("Close")); ok {
					t.Fatal("image dialog remained open")
				}
				// Let it fade away before it opens again.
				tt.Advance(time.Second)
			}

			open()
			if err := tt.Click(tr("Close")); err != nil {
				t.Fatal(err)
			}
			assertClosed()

			open()
			if v.Mobile {
				tt.ClickAt(ui.Point{X: 4, Y: 4})
			} else {
				tt.Key(0, ui.KeyEscape)
			}
			assertClosed()

			open()
			showConversation.Set(false)
			tt.Frame()
			showConversation.Set(true)
			tt.Frame()
			assertClosed()
		})
	}
}

// A cold file cache or a thumbnail arriving later must update an already
// mounted message without waiting for another conversation update.
func TestMessageThumbnailUpdatesAfterLoading(t *testing.T) {
	for _, delayed := range []bool{false, true} {
		name := "cold cache"
		if delayed {
			name = "delayed thumbnail"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sent.png")
			want := color.RGBA{G: 255, A: 255}
			img := image.NewRGBA(image.Rect(0, 0, 1, 1))
			img.SetRGBA(0, 0, want)
			var data bytes.Buffer
			if err := png.Encode(&data, img); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			thread := model.Thread{ID: 1, Messages: []model.Message{{ID: 1, Role: "user", Content: "Sent a picture", Images: []string{path}}}}
			host := newSnapshotHost(thread)
			v := NewConversationView(host)
			var arrive func()
			if delayed {
				previewPath := ui.NewSignal("")
				v.ImagePreview = func(string) func() ui.ImageSource { return FileImagePreview(previewPath.Get) }
				arrive = func() { previewPath.Set(path) }
			}
			tt := ui.NewTester(func() { v.MessageList(host.ViewThread) }, 600, 400)
			tt.Frame()
			if arrive != nil {
				arrive()
			}
			deadline := time.Now().Add(2 * time.Second)
			for {
				tt.Frame()
				if box, ok := tt.Find(tr("Image preview")); ok {
					center := box.Center()
					if tt.Image().RGBAAt(int(center.X), int(center.Y)) == want {
						break
					}
				}
				if time.Now().After(deadline) {
					t.Fatal("sent image stayed on the file placeholder")
				}
				time.Sleep(time.Millisecond)
			}
			if err := tt.Click(tr("Image preview")); err != nil {
				t.Fatal(err)
			}
			if _, ok := tt.Find(tr("Close")); !ok {
				t.Fatal("the loaded thumbnail did not open the image viewer")
			}
		})
	}
}

func TestGeneratedImagesRenderInlineAndOpenPreview(t *testing.T) {
	want := color.RGBA{R: 30, G: 140, B: 230, A: 255}
	img, err := ui.ParseSVG([]byte(`<svg width="320" height="200" viewBox="0 0 320 200"><rect width="320" height="200" fill="#1e8ce6"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	thread := model.Thread{ID: 1, Messages: []model.Message{
		{ID: 1, Role: "user", TurnID: "t1", Content: "Make two concepts"},
		{ID: 2, Role: "tool", Kind: "imageGeneration", Status: "completed", TurnID: "t1", ItemID: "g1", Content: "Image generation · completed\n/tmp/a.png", Images: []string{"file:///tmp/a.png"}},
		{ID: 3, Role: "tool", Kind: "imageGeneration", Status: "completed", TurnID: "t1", ItemID: "g2", Content: "Image generation · completed\n/tmp/b.png", Images: []string{"file:///tmp/b.png"}},
		{ID: 4, Role: "assistant", TurnID: "t1", Status: "completed", Content: "Here are the two concepts."},
	}}
	host := newSnapshotHost(thread)
	v := NewConversationView(host)
	v.ImagePreview = func(string) func() ui.ImageSource { return func() ui.ImageSource { return img } }
	tt := ui.NewTester(func() { v.MessageList(host.ViewThread) }, 744, 520)
	tt.Frame()
	tt.Advance(time.Second)

	// Generated images must be visible inline without expanding the 2-activity group.
	box, ok := tt.Find(tr("Generated image"))
	if !ok {
		t.Fatalf("generated image button not rendered inline; texts=%q", tt.Texts())
	}
	center := box.Center()
	if got := tt.Image().RGBAAt(int(center.X), int(center.Y)); got != want {
		t.Fatalf("inline generated image pixel = %v, want %v", got, want)
	}
	if err := tt.Click(tr("Generated image")); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find(tr("Close")); !ok {
		t.Fatal("clicking inline generated image did not open preview dialog")
	}
}
