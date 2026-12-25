package mobile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	conversation "miya/internal/chat/view"
	"miya/internal/fsutil"
	"miya/internal/mobile/miyanative"
	phoneproto "miya/internal/phone/protocol"
	phonetransfer "miya/internal/phone/transfer"
	"miya/internal/remote"
	"miya/internal/service/workspaces"
	"miya/internal/thumbnail"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type markdownImageOutcome struct {
	img ui.ImageSource
	err error
}

type mobileMarkdownImages struct {
	mu      sync.Mutex
	waiters map[string][]chan markdownImageOutcome
	aliases map[string][]string
	offline map[string]bool
}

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
		if source != "" && (m.Conn != conn || !m.Connected) {
			m.resolveMarkdownImage(source, nil, errors.New("Disconnected while loading image preview"))
		}
		return
	}
	if m.PreviewRetries == nil {
		m.PreviewRetries = map[string]int{}
	}
	attempt := m.PreviewRetries[source]
	if attempt >= 3 {
		m.resolveMarkdownImage(source, nil, errors.New("Unable to load image preview"))
		return
	}
	m.PreviewRetries[source] = attempt + 1
	gen := m.Generation
	time.AfterFunc(time.Second<<attempt, func() {
		m.onMain(gen, func() {
			if m.Conn == conn && m.Connected && m.PreviewPaths[source] == "" {
				delete(m.PreviewPaths, source)
				if m.hasMarkdownWaiters(source) {
					m.messageImagePath(source)
				}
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
				m.resolveMarkdownImageFromPath(source, path)
			} else if m.Conn != nil {
				r := m.ThreadRequest("image", m.Open)
				r.ImageSource = source
				m.sendPhoneAction(r)
			} else {
				m.markOfflineMarkdownImage(source)
				m.resolveMarkdownImage(source, nil, os.ErrNotExist)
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
		var img ui.ImageSource
		var err error
		if m.hasMarkdownInterest(preview.Source) {
			img, err = widgets.LoadImage(path)
		}
		m.onMain(gen, func() {
			if m.PreviewPaths == nil {
				m.PreviewPaths = map[string]string{}
			}
			m.PreviewPaths[preview.Source] = path
			if m.hasMarkdownInterest(preview.Source) {
				m.resolveMarkdownImage(preview.Source, img, err)
			}
			uiruntime.Invalidate()
		})
	}()
}

// loadMarkdownImage resolves an inline Markdown image (such as a desktop path
// or file:// URI) through the phone preview cache and remote desktop transfer.
// It runs on the Markdown renderer's worker goroutine.
func (m *App) loadMarkdownImage(src string) (ui.ImageSource, error) {
	if strings.HasPrefix(src, "data:") {
		return widgets.LoadImage(src)
	}
	resolved := widgets.ImageSourcePath(src)
	source := phoneproto.CanonicalLocalImageURI(resolved)
	if source == "" {
		return widgets.LoadImage(resolved)
	}

	ch := m.registerMarkdownWaiter(source, src)
	uiruntime.RunOnMain(func() {
		if path := m.messageImagePath(source); path != "" {
			m.resolveMarkdownImageFromPath(source, path)
		} else if m.Conn == nil {
			// If messageImagePath already saw an empty reservation while offline,
			// don't leave the Markdown worker waiting until timeout.
			if cached, ok := m.PreviewPaths[source]; ok && cached == "" {
				// Let an in-flight os.Stat finish; if we were already marked offline, resolve now.
				if m.isOfflineMarkdownImage(source) {
					m.resolveMarkdownImage(source, nil, os.ErrNotExist)
				}
			}
		}
	})

	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res.img, res.err
	case <-timer.C:
		m.removeMarkdownWaiter(source, ch)
		return nil, errors.New("Timed out loading image preview")
	}
}

func (m *App) registerMarkdownWaiter(source, rawSrc string) chan markdownImageOutcome {
	ch := make(chan markdownImageOutcome, 1)
	m.mdImages.mu.Lock()
	if m.mdImages.waiters == nil {
		m.mdImages.waiters = map[string][]chan markdownImageOutcome{}
	}
	if m.mdImages.aliases == nil {
		m.mdImages.aliases = map[string][]string{}
	}
	m.mdImages.waiters[source] = append(m.mdImages.waiters[source], ch)
	if rawSrc != "" && !slices.Contains(m.mdImages.aliases[source], rawSrc) {
		m.mdImages.aliases[source] = append(m.mdImages.aliases[source], rawSrc)
	}
	m.mdImages.mu.Unlock()
	return ch
}

func (m *App) removeMarkdownWaiter(source string, target chan markdownImageOutcome) {
	m.mdImages.mu.Lock()
	list := m.mdImages.waiters[source]
	for i, ch := range list {
		if ch == target {
			list = slices.Delete(list, i, i+1)
			break
		}
	}
	if len(list) == 0 {
		delete(m.mdImages.waiters, source)
	} else {
		m.mdImages.waiters[source] = list
	}
	m.mdImages.mu.Unlock()
}

func (m *App) hasMarkdownWaiters(source string) bool {
	m.mdImages.mu.Lock()
	n := len(m.mdImages.waiters[source])
	m.mdImages.mu.Unlock()
	return n > 0
}

func (m *App) hasMarkdownInterest(source string) bool {
	m.mdImages.mu.Lock()
	ok := len(m.mdImages.waiters[source]) > 0 || len(m.mdImages.aliases[source]) > 0
	m.mdImages.mu.Unlock()
	return ok
}

func (m *App) markOfflineMarkdownImage(source string) {
	m.mdImages.mu.Lock()
	if m.mdImages.offline == nil {
		m.mdImages.offline = map[string]bool{}
	}
	if len(m.mdImages.aliases[source]) > 0 {
		m.mdImages.offline[source] = true
	}
	m.mdImages.mu.Unlock()
}

func (m *App) isOfflineMarkdownImage(source string) bool {
	m.mdImages.mu.Lock()
	ok := m.mdImages.offline[source]
	m.mdImages.mu.Unlock()
	return ok
}

func (m *App) resolveMarkdownImageFromPath(source, path string) {
	if !m.hasMarkdownInterest(source) {
		return
	}
	go func() {
		img, err := widgets.LoadImage(path)
		m.resolveMarkdownImage(source, img, err)
	}()
}

func (m *App) resolveMarkdownImage(source string, img ui.ImageSource, err error) {
	m.mdImages.mu.Lock()
	waiters := m.mdImages.waiters[source]
	delete(m.mdImages.waiters, source)
	if img != nil {
		delete(m.mdImages.offline, source)
	}
	aliases := append([]string(nil), m.mdImages.aliases[source]...)
	m.mdImages.mu.Unlock()

	if img != nil && m.View != nil {
		m.View.SetMarkdownImage(source, img)
		for _, alias := range aliases {
			m.View.SetMarkdownImage(alias, img)
		}
	}
	res := markdownImageOutcome{img: img, err: err}
	for _, ch := range waiters {
		select {
		case ch <- res:
		default:
		}
	}
}

func (m *App) retryOfflineMarkdownImages() {
	if m.Open == 0 || m.Conn == nil {
		return
	}
	m.mdImages.mu.Lock()
	var sources []string
	for source := range m.mdImages.offline {
		sources = append(sources, source)
	}
	m.mdImages.mu.Unlock()
	for _, source := range sources {
		m.messageImagePath(source)
	}
}

func (m *App) resetMarkdownImages() {
	m.mdImages.mu.Lock()
	waiters := m.mdImages.waiters
	aliases := m.mdImages.aliases
	m.mdImages.waiters = nil
	m.mdImages.aliases = nil
	m.mdImages.offline = nil
	m.mdImages.mu.Unlock()

	if m.View != nil {
		for source, list := range aliases {
			m.View.SetMarkdownImage(source, nil)
			for _, alias := range list {
				m.View.SetMarkdownImage(alias, nil)
			}
		}
	}
	err := errors.New("Desktop connection reset")
	for _, list := range waiters {
		for _, ch := range list {
			select {
			case ch <- markdownImageOutcome{err: err}:
			default:
			}
		}
	}
}
