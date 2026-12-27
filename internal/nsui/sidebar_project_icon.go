package nsui

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"image/png"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"miya/internal/nswidgets"
	"miya/internal/prefs"
	projecticon "miya/internal/project/icon"
	projectmodel "miya/internal/project/model"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
)

func projectIconsShown(c Host) bool {
	if shown := c.State().ProjectIconsShown; shown != nil {
		return *shown
	}
	return prefs.ProjectIconsShown()
}

func setProjectIconsShown(c Host, show bool) {
	if c.State().ProjectIconsShown != nil {
		c.SetProjectIconsShown(show)
		return
	}
	prefs.SaveProjectIconsShown(show)
	uiruntime.Invalidate()
}

type projectIconKey struct {
	path, name, source string
	remote             bool
}

type projectIconEntry struct {
	key      projectIconKey
	done     chan struct{}
	graphic  *projecticon.Graphic
	expires  time.Time
	mu       sync.Mutex
	pngTint  core.Color
	pngBytes []byte
}

type projectIconCache struct {
	cx      *core.Scope
	host    Host
	mu      sync.Mutex
	entries map[string]*projectIconEntry
	rev     *core.Signal[int]
}

func newProjectIconCache(cx *core.Scope, c Host) *projectIconCache {
	return &projectIconCache{
		cx:      cx,
		host:    c,
		entries: map[string]*projectIconEntry{},
		rev:     core.NewSignal(cx, 0),
	}
}

func (cache *projectIconCache) iconNode(cx *core.Scope, p projectmodel.Project) core.Node {
	colors := nswidgets.ColorsOf(cx)
	shown := core.NewMemo(cx, Live(func() bool { return projectIconsShown(cache.host) }))
	iconData := core.NewMemoFunc(cx, func() []byte {
		if !shown.Get() {
			return nil
		}
		cache.rev.Get()
		return cache.pngFor(p, colors.Faint())
	}, bytes.Equal)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		data := iconData.Get()
		if len(data) == 0 {
			return nswidgets.Icon("folder", 16, colors.Faint)
		}
		return core.Image{
			Source:     core.ImageSource{Data: data},
			ResizeMode: core.Contain,
			Style:      core.Style{Width: core.Pt(16), Height: core.Pt(16), FlexShrink: core.NoShrink, CornerRadius: 3},
		}
	})
}

func (cache *projectIconCache) pngFor(p projectmodel.Project, tint core.Color) []byte {
	state := cache.host.State()
	key := projectIconKey{path: p.Path, name: p.Name, source: state.ReferenceSource, remote: cache.host.RemoteHost()}
	cache.mu.Lock()
	entry := cache.entries[p.Path]
	if entry != nil && entry.key != key {
		entry = nil
	}
	if entry != nil {
		select {
		case <-entry.done:
			if time.Now().Before(entry.expires) {
				cache.mu.Unlock()
				return entry.renderPNG(tint)
			}
		default:
			cache.mu.Unlock()
			return entry.renderPNG(tint)
		}
	}
	next := &projectIconEntry{key: key, done: make(chan struct{})}
	if entry != nil {
		entry.mu.Lock()
		next.pngBytes, next.pngTint = entry.pngBytes, entry.pngTint
		entry.mu.Unlock()
	}
	cache.entries[p.Path] = next
	cache.mu.Unlock()

	ctx := state.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	remote := state.Remote
	go func() {
		next.load(ctx, remote, key)
		cache.cx.Post(func() {
			cache.rev.Update(func(n int) int { return n + 1 })
		})
	}()
	return next.renderPNG(tint)
}

func (e *projectIconEntry) load(ctx context.Context, client *svcclient.Client, key projectIconKey) {
	ttl := 10 * time.Minute
	if key.remote && client != nil {
		var result json.RawMessage
		err := client.Call("host", svcproto.HostRequest{
			Action: "project-icon", Project: key.path, ProjectName: key.name, ProjectIconColor: true,
		}, &result)
		if err != nil {
			ttl = 15 * time.Second
		} else {
			e.graphic = decodeRemoteProjectIcon(result)
		}
	} else if !key.remote {
		e.graphic = projecticon.Load(ctx, key.path, key.name)
	} else {
		ttl = 15 * time.Second
	}
	e.expires = time.Now().Add(ttl)
	close(e.done)
}

func decodeRemoteProjectIcon(result json.RawMessage) *projecticon.Graphic {
	var icon svcproto.HostProjectIcon
	if err := json.Unmarshal(result, &icon); err != nil {
		if err := json.Unmarshal(result, &icon.PNG); err != nil {
			return nil
		}
		icon.Template = true
	}
	return projecticon.DecodePreview(icon.PNG, icon.Template)
}

func (e *projectIconEntry) renderPNG(tint core.Color) []byte {
	select {
	case <-e.done:
	default:
		e.mu.Lock()
		out := e.pngBytes
		e.mu.Unlock()
		return out
	}
	if e.graphic == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.pngBytes) > 0 && (!e.graphic.Template || e.pngTint == tint) {
		return e.pngBytes
	}
	nrgba := color.NRGBA{
		R: uint8((tint >> 24) & 0xff),
		G: uint8((tint >> 16) & 0xff),
		B: uint8((tint >> 8) & 0xff),
		A: uint8(tint & 0xff),
	}
	rgba := e.graphic.RenderRGBA(nrgba)
	if rgba == nil {
		return nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return nil
	}
	e.pngBytes = buf.Bytes()
	e.pngTint = tint
	return e.pngBytes
}
