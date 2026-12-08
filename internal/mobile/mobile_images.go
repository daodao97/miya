package mobile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	conversation "miya/internal/chat/view"
	"miya/internal/fsutil"
	"miya/internal/mobile/miyanative"
	phonetransfer "miya/internal/phone/transfer"
	"miya/internal/remote"
	"miya/internal/service/workspaces"
	"miya/internal/thumbnail"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// composerPhoto reads the preview asynchronously and caches it under the
// attachment path so the locally sent message can show the same preview.
func composerPhoto(ctx context.Context, path string) ui.ImageSource {
	widgets.ImageMu.Lock()
	cached := widgets.ImageCache[path]
	widgets.ImageMu.Unlock()
	if cached != nil {
		return cached
	}

	const maxPixels = 360
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	img, err := ui.DecodeBitmapScaled(data, maxPixels)
	if err != nil && runtime.GOOS == "ios" && ctx.Err() == nil {
		if data, err = miyanative.AttachmentThumbnail(ctx, path, maxPixels); err == nil {
			img, err = ui.DecodeBitmapScaled(data, maxPixels)
		}
	}
	if err != nil || ctx.Err() != nil {
		return nil
	}
	widgets.ImageMu.Lock()
	widgets.ImageCache[path] = img
	widgets.ImageMu.Unlock()
	return img
}

func (m *App) PreviewPath(source string) string {
	dir := m.CacheDir
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "miya-phone-previews", workspaces.CacheName(m.Link))
	}
	return filepath.Join(dir, "images", workspaces.CacheName(source)+".jpg")
}

// A full preview queue or an expired download must not leave an empty cache
// reservation forever. Retry with backoff, only on the connection that failed.
func (m *App) RetryImage(source string, conn *remote.Conn) {
	path, requested := m.PreviewPaths[source]
	if source == "" || !requested || m.Conn != conn || !m.Connected || path != "" {
		return
	}
	if m.PreviewRetries == nil {
		m.PreviewRetries = map[string]int{}
	}
	attempt := m.PreviewRetries[source]
	if attempt >= 3 {
		return
	}
	m.PreviewRetries[source] = attempt + 1
	gen := m.Generation
	time.AfterFunc(time.Second<<attempt, func() {
		m.onMain(gen, func() {
			if m.Conn == conn && m.Connected && m.PreviewPaths[source] == "" {
				delete(m.PreviewPaths, source)
				uiruntime.Invalidate()
			}
		})
	})
}

func (m *App) MessageImage(source string) ui.ImageSource {
	if path := m.messageImagePath(source); path != "" {
		return widgets.CachedImage(path)
	}
	return nil
}

func (m *App) messageImagePreview(source string) func() ui.ImageSource {
	if m.pendingImage(source) {
		return conversation.FileImagePreview(func() string { return source })
	}
	return conversation.FileImagePreview(func() string {
		m.revision().Get()
		return m.messageImagePath(source)
	})
}

func (m *App) pendingImage(source string) bool {
	for _, pending := range m.Outbox {
		if slices.Contains(pending.Message.Images, source) {
			return true
		}
	}
	return false
}

// Resolve a desktop attachment to a locally cached thumbnail, requesting
// a transfer when needed. The source in the message stays unchanged.
func (m *App) messageImagePath(source string) string {
	if m.pendingImage(source) {
		return source
	}
	if !strings.HasPrefix(source, "file://") && !filepath.IsAbs(source) {
		return source
	}
	if path, ok := m.PreviewPaths[source]; ok {
		return path
	}
	if m.PreviewPaths == nil {
		m.PreviewPaths = map[string]string{}
	}
	m.PreviewPaths[source] = ""
	path, gen := m.PreviewPath(source), m.Generation
	go func() {
		_, err := os.Stat(path)
		m.onMain(gen, func() {
			if m.PreviewPaths == nil {
				m.PreviewPaths = map[string]string{}
			}
			if err == nil {
				m.PreviewPaths[source] = path
			} else if m.Conn != nil {
				r := m.ThreadRequest("image", m.Open)
				r.ImageSource = source
				m.sendPhoneAction(r)
			}
			uiruntime.Invalidate()
		})
	}()
	return ""
}

// Keep the already-visible phone photo while the desktop's authoritative
// message replaces its local preview. Cache a bounded thumbnail off the UI
// thread instead of downloading that same image back over the connection.
func (m *App) keepSentImagePreviews(local, sources []string) map[string]bool {
	if len(local) != len(sources) || len(local) == 0 {
		return nil
	}
	if m.PreviewPaths == nil {
		m.PreviewPaths = map[string]string{}
	}
	retained := map[string]bool{}
	for i, source := range sources {
		if source == "" || m.PreviewPaths[source] != "" {
			continue
		}
		path, cached, gen := local[i], m.PreviewPath(source), m.Generation
		m.PreviewPaths[source], retained[path] = path, true
		go func() {
			data, err := os.ReadFile(path)
			if err != nil {
				return
			}
			data, err = thumbnail.Data(data)
			if err != nil || StorePhonePreview(cached, data) != nil {
				return
			}
			m.onMain(gen, func() {
				if m.PreviewPaths[source] == path {
					m.PreviewPaths[source] = cached
				}
				go os.Remove(path)
				uiruntime.Invalidate()
			})
		}()
	}
	return retained
}

func StorePhonePreview(path string, data []byte) error {
	if len(data) == 0 || len(data) > thumbnail.MaxBytes {
		return errors.New(tr("Invalid image preview"))
	}
	img, err := ui.DecodeImage(data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(path, func(f *os.File) error { _, err := f.Write(data); return err }); err != nil {
		return err
	}
	widgets.ImageMu.Lock()
	widgets.ImageCache[path] = img
	widgets.ImageMu.Unlock()
	phonetransfer.PruneOldUploads(filepath.Dir(path))
	return nil
}

func (m *App) ReceiveImage(preview thumbnail.Image) {
	path, gen := m.PreviewPath(preview.Source), m.Generation
	conn := m.Conn
	go func() {
		if StorePhonePreview(path, preview.Data) != nil {
			m.onMain(gen, func() { m.RetryImage(preview.Source, conn) })
			return
		}
		m.onMain(gen, func() {
			if m.PreviewPaths == nil {
				m.PreviewPaths = map[string]string{}
			}
			m.PreviewPaths[preview.Source] = path
			uiruntime.Invalidate()
		})
	}()
}
