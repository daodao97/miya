package nsmobile

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"miya/internal/chat/model"
	"miya/internal/nswidgets"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/prefs"
	projecticon "miya/internal/project/icon"
	"miya/internal/remote"
)

type mobileProjectIcons struct {
	shown        bool
	link, source string
	conn         *remote.Conn
	client       *http.Client
	entries      map[string]*mobileProjectIcon
}

type mobileProjectIcon struct {
	name     string
	pending  *http.Client
	expires  time.Time
	graphic  *projecticon.Graphic
	pngTint  core.Color
	pngBytes []byte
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

func (m *App) projectIconsShown() bool {
	if shown := m.State.ProjectIconsShown; shown != nil {
		return *shown
	}
	return m.projectIconState().shown
}

func (m *App) setProjectIconsShown(shown bool) {
	if m.State.ProjectIconsShown != nil {
		if m.Connected && m.Conn != nil {
			conn := m.Conn
			val := shown
			go func() { _ = conn.Send(remote.Request{Op: "project-icons", ProjectIconsShown: &val}) }()
		}
		return
	}
	m.projectIconState().shown = shown
	prefs.SaveProjectIconsShown(shown)
}

func (m *App) projectIconNode(cx *core.Scope, project model.ProjectSnapshot) core.Node {
	colors := nswidgets.ColorsOf(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		m.revision.Get()
		entry := m.loadProjectIcon(project)
		if entry == nil || entry.graphic == nil {
			return nswidgets.Icon("folder", 18, colors.Muted)
		}
		tint := colors.Muted()
		if len(entry.pngBytes) == 0 || (entry.graphic.Template && entry.pngTint != tint) {
			nrgba := color.NRGBA{
				R: uint8((tint >> 24) & 0xff),
				G: uint8((tint >> 16) & 0xff),
				B: uint8((tint >> 8) & 0xff),
				A: uint8(tint & 0xff),
			}
			if rgba := entry.graphic.RenderRGBA(nrgba); rgba != nil {
				var buf bytes.Buffer
				if png.Encode(&buf, rgba) == nil {
					entry.pngBytes = buf.Bytes()
					entry.pngTint = tint
				}
			}
		}
		if len(entry.pngBytes) == 0 {
			return nswidgets.Icon("folder", 18, colors.Muted)
		}
		return core.Image{
			Source:     core.ImageSource{Data: entry.pngBytes},
			ResizeMode: core.Contain,
			Style:      core.Style{Width: core.Pt(18), Height: core.Pt(18), FlexShrink: core.NoShrink, CornerRadius: 3},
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
	gen, p := m.Generation, project.Path
	go func() {
		graphic, err := fetchProjectIcon(context.Background(), client, p)
		m.cx.Post(func() {
			if m.Generation != gen || state.entries[p] != entry || state.client != client || m.Conn != state.conn {
				return
			}
			entry.pending = nil
			if err != nil {
				entry.expires = time.Now().Add(15 * time.Second)
				return
			}
			entry.expires = time.Now().Add(10 * time.Minute)
			entry.graphic, entry.pngBytes = graphic, nil
			m.change()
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
