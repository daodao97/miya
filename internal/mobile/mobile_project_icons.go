package mobile

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/prefs"
	projecticon "miya/internal/project/icon"
	"miya/internal/remote"
	"miya/internal/widgets"
)

type mobileProjectIcons struct {
	shown        bool
	link, source string
	conn         *remote.Conn
	client       *http.Client
	entries      map[string]*mobileProjectIcon
}

type mobileProjectIcon struct {
	name    string
	pending *http.Client
	expires time.Time
	graphic *projecticon.Graphic
	bitmap  *ui.Bitmap
	tint    s.Color
}

func (m *App) projectIconState() *mobileProjectIcons {
	if m.projectIcons == nil {
		m.projectIcons = &mobileProjectIcons{shown: prefs.ProjectIconsShown()}
	}
	state := m.projectIcons
	if state.link != m.Link || state.source != m.State.ReferenceSource {
		state.link, state.source = m.Link, m.State.ReferenceSource
		state.entries = nil
	}
	return state
}

func (m *App) projectIconSetting() {
	shown := m.projectIconsShown()
	title := tr("Show project icons")
	shared := m.State.ProjectIconsShown != nil
	m.settingsSwitchRow("project-icons", title, &shown, title, shared && (!m.Connected || m.Conn == nil), func() {
		if shared {
			conn := m.Conn
			go func() { _ = conn.Send(remote.Request{Op: "project-icons", ProjectIconsShown: &shown}) }()
			return
		}
		m.projectIconState().shown = shown
		prefs.SaveProjectIconsShown(shown)
	})
}

func (m *App) projectIconsShown() bool {
	if shown := m.State.ProjectIconsShown; shown != nil {
		return *shown
	}
	return m.projectIconState().shown
}

func (m *App) drawProjectIcon(project model.ProjectSnapshot) {
	m.drawProjectIconFrom(func() model.ProjectSnapshot { return project })
}

func (m *App) drawProjectIconFrom(project func() model.ProjectSnapshot) {
	ui.DynamicOn(func() *ui.Bitmap {
		m.revision().Get()
		entry := m.loadProjectIcon(project())
		if entry == nil || entry.graphic == nil {
			return nil
		}
		tint := m.Pal.muted
		if entry.bitmap == nil || entry.graphic.Template && entry.tint != tint {
			entry.bitmap, entry.tint = entry.graphic.Bitmap(tint), tint
		}
		return entry.bitmap
	}, func(icon *ui.Bitmap) {
		if icon != nil {
			ui.Image(icon).Fit(ui.Contain).Style(s.Width(18), s.Height(18), s.NoShrink(true), s.Radius(3))
		} else {
			widgets.Icon("folder", 18, m.Pal.muted)
		}
	})
}

func (m *App) loadProjectIcon(project model.ProjectSnapshot) *mobileProjectIcon {
	if project.Path == "" || !m.State.ProjectIcons || !m.projectIconsShown() {
		return nil
	}
	state := m.projectIconState()
	entry := state.entries[project.Path]
	if entry != nil && entry.name != project.Name {
		entry = nil
	}
	if !m.Connected || m.Conn == nil {
		return entry
	}
	if state.conn != m.Conn {
		if state.client != nil {
			state.client.CloseIdleConnections()
		}
		conn := m.Conn
		state.conn = conn
		state.client = &http.Client{
			Transport: &http.Transport{
				DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return conn.DialFiles(ctx) },
				MaxConnsPerHost: 4, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
			},
			Timeout:       20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if entry == nil {
		if state.entries == nil {
			state.entries = make(map[string]*mobileProjectIcon)
		}
		entry = &mobileProjectIcon{name: project.Name}
		state.entries[project.Path] = entry
	}
	client := state.client
	if entry.pending == client || time.Now().Before(entry.expires) {
		return entry
	}
	entry.pending = client
	gen, path := m.Generation, project.Path
	go func() {
		graphic, err := fetchProjectIcon(context.Background(), client, path)
		m.onMain(gen, func() {
			if state.entries[path] != entry || state.client != client || m.Conn != state.conn {
				return
			}
			entry.pending = nil
			if err != nil {
				entry.expires = time.Now().Add(15 * time.Second)
				return
			}
			entry.expires = time.Now().Add(10 * time.Minute)
			entry.graphic, entry.bitmap = graphic, nil
		})
	}()
	return entry
}

func fetchProjectIcon(ctx context.Context, client *http.Client, project string) (*projecticon.Graphic, error) {
	url := "http://desktop/" + phoneproto.ProjectFileID(project) + "/" + phoneproto.ProjectIconFile
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	reply, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
	if reply.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if reply.StatusCode != http.StatusOK {
		return nil, errors.New("project icon unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(reply.Body, projecticon.MaxPreviewBytes+1))
	if err != nil {
		return nil, err
	}
	icon := projecticon.DecodePreview(data, reply.Header.Get(phoneproto.ProjectIconTemplate) == "true")
	if icon == nil {
		return nil, errors.New("invalid project icon")
	}
	return icon, nil
}
