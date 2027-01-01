package desktopui

import (
	"context"
	"encoding/json"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/prefs"
	projecticon "miya/internal/project/icon"
	projectmodel "miya/internal/project/model"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/widgets"
)

func (app *App) projectIconPreferences() *App {
	if hub := app.WorkspaceHub; hub != nil && hub.root != nil {
		return hub.root
	}
	return app
}

func (app *App) setProjectIconsShown(show bool) {
	if app.C.State().ProjectIconsShown != nil {
		app.C.SetProjectIconsShown(show)
		return
	}
	owner := app.projectIconPreferences()
	owner.showProjectIcons = show
	prefs.SaveProjectIconsShown(show)
	owner.Bump()
}

func (app *App) projectIconsShown() bool {
	if shown := app.C.State().ProjectIconsShown; shown != nil {
		return *shown
	}
	return app.projectIconPreferences().showProjectIcons
}

type projectIconKey struct {
	path, name, source string
	remote             bool
}

type projectIconEntry struct {
	key     projectIconKey
	done    chan struct{}
	graphic *projecticon.Graphic
	expires time.Time

	// Bitmap creation and tint changes happen on the UI thread.
	bitmap *ui.Bitmap
	tint   s.Color
}

func (app *App) sidebarProjectIcon(p projectmodel.Project) {
	view := ui.Current()
	ui.DynamicOn(func() *ui.Bitmap {
		app.track()
		app.projectIconPreferences().revSignal().Get()
		tint := view.Theme().Resolve(widgets.Faint)
		if app.projectIconsShown() {
			return app.projectIcon(view, p, tint)
		}
		return nil
	}, func(icon *ui.Bitmap) {
		if icon != nil {
			ui.Image(icon).Fit(ui.Contain).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Radius(3))
		} else {
			widgets.Icon("folder", 16, widgets.Faint)
		}
	})
}

func (app *App) projectIcon(view *ui.Context, p projectmodel.Project, tint s.Color) *ui.Bitmap {
	state := app.C.State()
	key := projectIconKey{path: p.Path, name: p.Name, source: state.ReferenceSource, remote: app.C.RemoteHost()}
	entry := app.projectIcons[p.Path]
	if entry != nil && entry.key != key {
		entry = nil
	}
	if entry != nil {
		select {
		case <-entry.done:
			if time.Now().Before(entry.expires) {
				return entry.bitmapFor(tint)
			}
		default:
			return entry.bitmapFor(tint)
		}
	}

	ctx := state.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	next := &projectIconEntry{key: key, done: make(chan struct{})}
	if entry != nil {
		next.bitmap, next.tint = entry.bitmap, entry.tint
	}
	if app.projectIcons == nil {
		app.projectIcons = make(map[string]*projectIconEntry)
	}
	app.projectIcons[p.Path] = next
	go func() {
		next.load(ctx, state.Remote, key)
		view.Post(app.Bump)
	}()
	return next.bitmap
}

var remoteProjectIconSem = make(chan struct{}, 4)

func (entry *projectIconEntry) load(ctx context.Context, client *svcclient.Client, key projectIconKey) {
	ttl := 10 * time.Minute
	if key.remote && client != nil {
		select {
		case remoteProjectIconSem <- struct{}{}:
			defer func() { <-remoteProjectIconSem }()
		case <-ctx.Done():
			entry.expires = time.Now().Add(15 * time.Second)
			close(entry.done)
			return
		}
		var result json.RawMessage
		err := client.Call("host", svcproto.HostRequest{
			Action: "project-icon", Project: key.path, ProjectName: key.name, ProjectIconColor: true,
		}, &result)
		if err != nil {
			ttl = 15 * time.Second
		} else {
			entry.graphic = decodeRemoteProjectIcon(result)
		}
	} else if !key.remote {
		entry.graphic = projecticon.Load(ctx, key.path, key.name)
	} else {
		ttl = 15 * time.Second
	}
	entry.expires = time.Now().Add(ttl)
	close(entry.done)
}

func decodeRemoteProjectIcon(result json.RawMessage) *projecticon.Graphic {
	var icon svcproto.HostProjectIcon
	if err := json.Unmarshal(result, &icon); err != nil {
		// Older hosts return a bare PNG mask.
		if err := json.Unmarshal(result, &icon.PNG); err != nil {
			return nil
		}
		icon.Template = true
	}
	return projecticon.DecodePreview(icon.PNG, icon.Template)
}

func (entry *projectIconEntry) bitmapFor(tint s.Color) *ui.Bitmap {
	select {
	case <-entry.done:
	default:
		return entry.bitmap
	}
	if entry.graphic == nil {
		entry.bitmap = nil
		return nil
	}
	graphic := entry.graphic
	if entry.bitmap == nil || graphic.Template && entry.tint != tint {
		entry.bitmap, entry.tint = graphic.Bitmap(tint), tint
	}
	return entry.bitmap
}
