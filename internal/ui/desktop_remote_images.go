package desktopui

import (
	"container/list"
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/async"
	conversation "miya/internal/chat/view"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

const maxDesktopRemoteImages = 128

type remoteImageResult struct {
	done  chan struct{}
	image ui.ImageSource
	err   error
}

// Namespaced by server identity; the same absolute path on two machines
// must never share an image. Only thumbnails enter the client memory cache,
// bounded by LRU eviction.
var desktopRemoteImages = struct {
	mu      sync.Mutex
	entries map[string]*remoteImageResult
	lru     *list.List
	index   map[string]*list.Element
}{
	entries: map[string]*remoteImageResult{},
	lru:     list.New(),
	index:   map[string]*list.Element{},
}

func deleteDesktopRemoteImage(key string, entry *remoteImageResult) {
	desktopRemoteImages.mu.Lock()
	if desktopRemoteImages.entries[key] == entry {
		delete(desktopRemoteImages.entries, key)
		if el, ok := desktopRemoteImages.index[key]; ok {
			desktopRemoteImages.lru.Remove(el)
			delete(desktopRemoteImages.index, key)
		}
	}
	desktopRemoteImages.mu.Unlock()
}

func (app *App) remoteImage(src string) *remoteImageResult {
	c := app.C
	return remoteImageFor(c.State().Remote, c.State().ReferenceSource, src)
}

func remoteImageFor(cl *svcclient.Client, source, src string) *remoteImageResult {
	key := source + "\x00" + src
	desktopRemoteImages.mu.Lock()
	if entry, ok := desktopRemoteImages.entries[key]; ok {
		if el, has := desktopRemoteImages.index[key]; has {
			desktopRemoteImages.lru.MoveToFront(el)
		}
		desktopRemoteImages.mu.Unlock()
		return entry
	}
	entry := &remoteImageResult{done: make(chan struct{})}
	desktopRemoteImages.entries[key] = entry
	desktopRemoteImages.index[key] = desktopRemoteImages.lru.PushFront(key)
	for desktopRemoteImages.lru.Len() > maxDesktopRemoteImages {
		back := desktopRemoteImages.lru.Back()
		if back == nil {
			break
		}
		evictKey := back.Value.(string)
		desktopRemoteImages.lru.Remove(back)
		delete(desktopRemoteImages.index, evictKey)
		delete(desktopRemoteImages.entries, evictKey)
	}
	desktopRemoteImages.mu.Unlock()

	go func() {
		var data []byte
		if cl == nil {
			entry.err = svcproto.ErrClosed
		} else {
			entry.err = cl.Call("host", svcproto.HostRequest{Action: "preview", Path: src}, &data)
		}
		if entry.err == nil {
			entry.image, entry.err = ui.DecodeImage(data)
		}
		close(entry.done)
		if entry.err != nil {
			time.AfterFunc(5*time.Second, func() {
				deleteDesktopRemoteImage(key, entry)
				uiruntime.Invalidate()
			})
		}
		uiruntime.Invalidate()
	}()
	return entry
}

func (app *App) remoteMessageImage(src string) func() ui.ImageSource {
	if strings.HasPrefix(src, "data:") {
		return conversation.FileImagePreview(func() string { return src })
	}
	return app.remoteImage(src).preview()
}

func (r *remoteImageResult) preview() func() ui.ImageSource {
	select {
	case <-r.done:
		img := r.image
		return func() ui.ImageSource { return img }
	default:
	}
	return ui.NewAsync(nil, func(ctx context.Context, _ string) (ui.ImageSource, error) {
		select {
		case <-r.done:
			return r.image, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}).Get
}

func (app *App) loadRemoteImage(ctx context.Context, src string) (ui.ImageSource, error) {
	if strings.HasPrefix(src, "data:") {
		return widgets.LoadImage(src)
	}
	c := app.C
	type imageHost struct {
		client *svcclient.Client
		source string
	}
	host, ok := async.OnMain(c.State().Ctx, c.Dispatch, func() imageHost { return imageHost{c.State().Remote, c.State().ReferenceSource} })
	if !ok {
		return nil, c.State().Ctx.Err()
	}
	entry := remoteImageFor(host.client, host.source, src)
	select {
	case <-entry.done:
		return entry.image, entry.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func serverAttachmentSource(path string) string {
	return (&url.URL{Scheme: "file", Path: strings.TrimPrefix(path, "miya-server:")}).String()
}
