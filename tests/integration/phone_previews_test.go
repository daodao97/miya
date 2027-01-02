package integration

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
	"miya/internal/mobile"
	phoneproto "miya/internal/phone/protocol"
	phoneserver "miya/internal/phone/server"
	phonetransfer "miya/internal/phone/transfer"
	"miya/internal/remote"
	"miya/internal/thumbnail"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

func TestPhonePreviewSurvivesSendAndRelaunch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	local := filepath.Join(t.TempDir(), "selected.png")
	if err := os.WriteFile(local, testPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	upload, err := phonetransfer.ReadImages([]string{local})
	if err != nil {
		t.Fatal(err)
	}
	paths, err := phoneserver.SaveImages(upload)
	if err != nil {
		t.Fatal(err)
	}
	source := chattext.LocalImageURI(paths[0])
	// Dispatch the asynchronous file work deterministically on this thread.
	calls := make(chan func(), 8)
	oldDispatch := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { calls <- f }
	t.Cleanup(func() { uiruntime.RunOnMain = oldDispatch })
	next := func() {
		t.Helper()
		select {
		case f := <-calls:
			f()
		case <-time.After(time.Minute):
			t.Fatal("preview file work did not complete")
		}
	}
	m := testMobileApp()
	m.DataDir = t.TempDir()
	m.OpenDiskCache(m.Link)
	t.Cleanup(func() { m.FlushCache(true) })
	th := m.State.Projects[0].Threads[0]
	th.HistoryLoaded = true
	m.OpenThread(th)
	m.ShowThread(th)
	beginMobileSend(m, "look", []string{local})
	m.Sent(th.ID, "")
	th.Messages = []model.Message{{ID: 10, Role: "user", Images: []string{source}, Content: "look"}}
	sync := phoneserver.NewThreadSync(nil)
	delta, _ := sync.Update(th)
	m.ReceiveThread(th.ID, delta)
	next()
	if m.MessageImage(source) == nil || len(m.Images) != 0 {
		t.Fatal("sent photo has no preview after composer attachments were cleared")
	}
	tt := ui.NewTester(m.ViewRoot, 390, 750)
	tt.Frame()
	if _, ok := tt.Find("Image preview"); !ok {
		t.Fatal("sent image is missing from the conversation")
	}
	m.FlushCache(true)
	// An offline relaunch uses its own bytes, even without the desktop file.
	os.Remove(paths[0])
	n := testMobileApp()
	n.Connected = false
	n.DataDir = m.DataDir
	n.OpenDiskCache(n.Link)
	widgets.ImageMu.Lock()
	delete(widgets.ImageCache, n.PreviewPath(source))
	widgets.ImageMu.Unlock()
	if n.MessageImage(source) != nil {
		t.Fatal("disk lookup should run off the UI thread")
	}
	next()
	if _, err := widgets.LoadImage(n.PreviewPaths[source]); err != nil || n.MessageImage(source) == nil {
		t.Fatalf("offline relaunch lost its preview: %v", err)
	}
	if got := n.CachedMessages(th.ServerID); len(got) != 1 || got[0].Images[0] != source {
		t.Fatal("preview caching changed message identities")
	}
	if err := mobile.StorePhonePreview(filepath.Join(t.TempDir(), "invalid.jpg"), []byte("not an image")); err == nil {
		t.Fatal("invalid image bytes were accepted")
	}
}

func TestPhoneDeltaDetectsChangedImageSource(t *testing.T) {
	th := longThread(1)
	th.Messages[0].Images = []string{"file:///desktop/first.png"}
	sync := phoneserver.NewThreadSync(nil)
	sync.Update(th)
	th.Messages[0].Images = []string{"file:///desktop/other.png"}
	delta, changed := sync.Update(th)
	if !changed || len(delta.Changed) != 1 || !sync.HasImage(th.Messages[0].Images[0]) || sync.HasImage("file:///desktop/first.png") {
		t.Fatal("image replacement did not update the phone")
	}
}

func TestPhonePreviewRetryReleasesPendingButKeepsCompletedCache(t *testing.T) {
	calls := make(chan func(), 4)
	old := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { calls <- f }
	t.Cleanup(func() { uiruntime.RunOnMain = old })
	m := testMobileApp()
	conn := new(remote.Conn)
	m.Conn, m.Connected = conn, true
	m.PreviewPaths = map[string]string{"pending": "", "completed": ""}
	m.RetryImage("pending", conn)
	m.RetryImage("completed", conn)
	m.PreviewPaths["completed"] = "cached.jpg"
	for range 2 {
		select {
		case f := <-calls:
			f()
		case <-time.After(3 * time.Second):
			t.Fatal("retry never ran")
		}
	}
	if _, ok := m.PreviewPaths["pending"]; ok {
		t.Fatal("failed preview still suppresses a fresh request")
	}
	if m.PreviewPaths["completed"] != "cached.jpg" {
		t.Fatal("retry discarded a completed preview")
	}
}

func TestPhonePreviewRetryDoesNotTouchReconnectedSession(t *testing.T) {
	calls := make(chan func(), 2)
	old := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { calls <- f }
	t.Cleanup(func() { uiruntime.RunOnMain = old })
	m := testMobileApp()
	conn := new(remote.Conn)
	m.Conn, m.Connected = conn, true
	m.PreviewPaths = map[string]string{"photo": ""}
	m.RetryImage("photo", conn)
	m.Conn = new(remote.Conn)
	select {
	case f := <-calls:
		f()
	case <-time.After(3 * time.Second):
		t.Fatal("retry never ran")
	}
	if _, ok := m.PreviewPaths["photo"]; !ok {
		t.Fatal("old transfer invalidated the new session")
	}
	m.PreviewRetries = map[string]int{"photo": 3}
	m.RetryImage("photo", m.Conn)
	if m.PreviewRetries["photo"] != 3 {
		t.Fatal("retry budget was not enforced")
	}
}

func TestPhonePreviewIsBoundedAndKeepsOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large image.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1600, 800))
	img.Set(10, 10, color.RGBA{R: 255, A: 255})
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
	original, _ := os.ReadFile(path)
	thumb, err := thumbnail.File(chattext.LocalImageURI(path))
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(thumb))
	if err != nil || config.Width != thumbnail.Edge || config.Height != thumbnail.Edge/2 || len(thumb) > thumbnail.MaxBytes {
		t.Fatalf("invalid thumbnail: %+v, bytes=%d, err=%v", config, len(thumb), err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(original, after) {
		t.Fatal("thumbnail generation modified the original")
	}
}

func TestPhoneMarkdownLocalImagesSyncAndLoad(t *testing.T) {
	dir := t.TempDir()
	lightPath := filepath.Join(dir, "geometric-avatars-light.png")
	secretPath := filepath.Join(dir, "secret.png")
	if err := os.WriteFile(lightPath, testPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretPath, testPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	lightURI := phoneproto.CanonicalLocalImageURI(lightPath)
	secretURI := phoneproto.CanonicalLocalImageURI(secretPath)

	// 1. Server authorizes Markdown-embedded absolute image path & serves its thumbnail,
	// while still rejecting unmentioned files.
	th := model.Thread{
		ID:            1,
		ServerID:      "s1",
		HistoryLoaded: true,
		Messages: []model.Message{
			{
				ID:      10,
				Role:    "assistant",
				Content: "Preview:\n\n![Light 预览](" + lightPath + ")\n",
			},
		},
	}
	sync := phoneserver.NewThreadSync(nil)
	sync.Update(th)
	if !sync.HasImage(lightURI) || sync.HasImage(secretURI) {
		t.Fatalf("unexpected HasImage state: light=%v secret=%v", sync.HasImage(lightURI), sync.HasImage(secretURI))
	}

	c := serverController(t.TempDir(), "")
	c.Run = func(f func()) { f() }
	c.SetThreads([]model.Thread{th})
	conn := &binaryPreviewConnection{}
	var frames []remote.Frame
	send := func(f remote.Frame) bool { frames = append(frames, f); return true }
	if !c.SendPhonePreview(context.Background(), conn, remote.Request{Thread: 1, ServerID: "s1", ImageSource: lightURI}, false, send) {
		t.Fatal("SendPhonePreview for markdown image failed")
	}
	if conn.source != lightURI || len(conn.image) == 0 || len(frames) != 0 {
		t.Fatalf("expected binary thumbnail for markdown image, got source=%q bytes=%d frames=%d", conn.source, len(conn.image), len(frames))
	}
	thumbData := append([]byte(nil), conn.image...)

	conn.source, conn.image = "", nil
	if !c.SendPhonePreview(context.Background(), conn, remote.Request{Thread: 1, ServerID: "s1", ImageSource: secretURI}, false, send) {
		t.Fatal("SendPhonePreview error reply failed")
	}
	if len(conn.image) != 0 || len(frames) != 1 || frames[0].Error == "" {
		t.Fatal("SendPhonePreview leaked unmentioned file")
	}

	// 2. Mobile Md.LoadImage fetches remote thumbnail via ReceiveImage and caches it for offline relaunch.
	calls := make(chan func(), 16)
	oldDispatch := uiruntime.RunOnMain
	uiruntime.RunOnMain = func(f func()) { calls <- f }
	t.Cleanup(func() { uiruntime.RunOnMain = oldDispatch })
	drain := func() {
		t.Helper()
		for {
			select {
			case f := <-calls:
				f()
			default:
				return
			}
		}
	}

	m := testMobileApp()
	m.DataDir = t.TempDir()
	m.CacheDir = t.TempDir()
	m.Conn, m.Connected = new(remote.Conn), true
	m.Open = 1

	type loadResult struct {
		img ui.ImageSource
		err error
	}
	done := make(chan loadResult, 1)
	go func() {
		img, err := m.View.Md.LoadImage(t.Context(), lightPath)
		done <- loadResult{img: img, err: err}
	}()

	// Wait for the initial main-thread lookup & os.Stat completion.
	deadline := time.After(5 * time.Second)
	for {
		select {
		case f := <-calls:
			f()
			if _, ok := m.PreviewPaths[lightURI]; ok {
				goto deliver
			}
		case <-deadline:
			t.Fatal("mobile did not reserve markdown image request")
		}
	}
deliver:
	// Deliver the thumbnail received from Mac.
	m.ReceiveImage(thumbnail.Image{Source: lightURI, Data: thumbData})
	for {
		select {
		case f := <-calls:
			f()
		case res := <-done:
			if res.err != nil || res.img == nil {
				t.Fatalf("mobile Md.LoadImage failed: img=%v err=%v", res.img, res.err)
			}
			goto offline
		case <-time.After(5 * time.Second):
			t.Fatal("mobile Md.LoadImage did not resolve after ReceiveImage")
		}
	}

offline:
	drain()
	// Remove desktop original and verify an offline mobile relaunch loads from local preview cache.
	os.Remove(lightPath)
	n := testMobileApp()
	n.DataDir = m.DataDir
	n.CacheDir = m.CacheDir
	n.Conn, n.Connected = nil, false
	widgets.ImageMu.Lock()
	delete(widgets.ImageCache, n.PreviewPath(lightURI))
	widgets.ImageMu.Unlock()

	doneOffline := make(chan loadResult, 1)
	go func() {
		img, err := n.View.Md.LoadImage(t.Context(), lightPath)
		doneOffline <- loadResult{img: img, err: err}
	}()
	for {
		select {
		case f := <-calls:
			f()
		case res := <-doneOffline:
			if res.err != nil || res.img == nil {
				t.Fatalf("offline mobile Md.LoadImage failed: img=%v err=%v", res.img, res.err)
			}
			return
		case <-time.After(5 * time.Second):
			t.Fatal("offline mobile Md.LoadImage timed out")
		}
	}
}
