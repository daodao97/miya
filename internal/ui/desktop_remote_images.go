package desktopui

import (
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

type remoteImageResult struct {
	done  chan struct{}
	image ui.ImageSource
	err   error
}

// Namespaced by server identity; the same absolute path on two machines
// must never share an image. Only thumbnails enter the client memory cache.
var desktopRemoteImages sync.Map

func (app *App) remoteImage(src string) *remoteImageResult {
	c := app.C
	return remoteImageFor(c.State().Remote, c.State().ReferenceSource, src)
}

func remoteImageFor(cl *svcclient.Client, source, src string) *remoteImageResult {
	key := source + "\x00" + src
	next := &remoteImageResult{done: make(chan struct{})}
	actual, loaded := desktopRemoteImages.LoadOrStore(key, next)
	entry := actual.(*remoteImageResult)
	if !loaded {
		go func() {
			var data []byte
			entry.err = cl.Call("host", svcproto.HostRequest{Action: "preview", Path: src}, &data)
			if entry.err == nil {
				entry.image, entry.err = ui.DecodeImage(data)
			}
			close(entry.done)
			if entry.err != nil {
				time.AfterFunc(5*time.Second, func() { desktopRemoteImages.CompareAndDelete(key, entry); uiruntime.Invalidate() })
			}
			uiruntime.Invalidate()
		}()
	}
	return entry
}

func (app *App) remoteMessageImage(src string) func() ui.ImageSource {
	if strings.HasPrefix(src, "data:") {
		return conversation.FileImagePreview(func() string { return src })
	}
	return app.remoteImage(src).preview().Get
}

func (r *remoteImageResult) preview() *ui.Async[ui.ImageSource] {
	return ui.NewAsync(nil, func(ctx context.Context, _ string) (ui.ImageSource, error) {
		select {
		case <-r.done:
			return r.image, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
}

func (app *App) loadRemoteImage(src string) (ui.ImageSource, error) {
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
	<-entry.done
	return entry.image, entry.err
}

func serverAttachmentSource(path string) string {
	return (&url.URL{Scheme: "file", Path: strings.TrimPrefix(path, "miya-server:")}).String()
}
