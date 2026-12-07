package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	rt "miya/internal/runtime"
	"miya/internal/runtime/tracker"
	webservice "miya/internal/runtime/web"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type mobileWebServices struct {
	ref              model.ThreadRef
	runtimeSupported bool
	Runtime          *tracker.ConversationRuntime
	Project          string
	conn             *remote.Conn
	supported        bool
	Loading          bool
	requestedAt      time.Time
	Services         []webservice.Service
	Err              string
	Cancel           context.CancelFunc
}

func (m *App) clearWebServices() {
	if m.WebServices != nil && m.WebServices.Cancel != nil {
		m.WebServices.Cancel()
	}
	m.WebServices = nil
}

func (m *App) OpenWebServices(project string) {
	m.clearWebServices()
	m.WebProject, m.WebManual, m.WebDetails = project, false, false
	m.WebRef = model.ThreadRef{}
	if m.Open != 0 {
		t, p := m.find(m.Open)
		if p.Path == project && t.ServerID != "" {
			m.WebRef = model.ThreadRef{Source: m.State.ReferenceSource, Backend: model.ThreadAgent(t), SessionID: t.ServerID}
		}
	}
	m.Router().Push("/web")
}

func (m *App) ProjectWebServices() *mobileWebServices {
	project := m.WebProject
	if project == "" {
		project = m.selectedProject().Path
	}
	if state := m.WebServices; state != nil && state.Project == project && state.conn == m.Conn && state.ref == m.WebRef && state.runtimeSupported == m.State.Runtime && state.supported == m.webServicesSupported() {
		if state.ref.SessionID != "" && !state.Loading && time.Since(state.requestedAt) > 5*time.Second {
			m.requestWebServices(state)
		}
		return state
	}
	m.clearWebServices()
	state := &mobileWebServices{Project: project, conn: m.Conn, ref: m.WebRef, runtimeSupported: m.State.Runtime, supported: m.webServicesSupported()}
	m.WebServices = state
	m.requestWebServices(state)
	return state
}

func (m *App) requestWebServices(state *mobileWebServices) {
	if !m.Connected || m.Conn == nil || !state.supported || state.Project == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	state.Cancel, state.Loading, state.requestedAt = cancel, true, time.Now()
	gen := m.Generation
	go func() {
		defer cancel()
		var services []webservice.Service
		var result *tracker.ConversationRuntime
		var err error
		if state.ref.SessionID != "" {
			var value tracker.ConversationRuntime
			value, err = FetchPhoneRuntime(ctx, state.conn.DialFiles, state.Project, state.ref)
			services = value.Services
			result = &value
		} else {
			services, err = FetchPhoneWebServices(ctx, state.conn.DialFiles, state.Project)
		}
		m.onMain(gen, func() {
			if m.WebServices != state || m.Conn != state.conn {
				return
			}
			state.Loading = false
			state.Err = ""
			if err == nil {
				state.Services, state.Runtime = services, result
			}
			if err != nil {
				state.Err = tr("Unable to load runtime information. Refresh or enter a port manually.")
				if state.Runtime != nil {
					widgets.RuntimeObservationLost(state.Runtime)
				}
				state.Services = nil
			}
		})
	}()
}

func FetchPhoneWebServices(ctx context.Context, dial func(context.Context) (net.Conn, error), project string) ([]webservice.Service, error) {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://desktop/"+phoneproto.ProjectFileID(project)+"/"+webservice.ProjectFile, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("project web services unavailable")
	}
	var services []webservice.Service
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&services); err != nil {
		return nil, err
	}
	for _, service := range services {
		if !webservice.ValidHost(service.Host, service.RuntimeToken) {
			return nil, errors.New("invalid service address")
		}
		if _, err := webservice.ParsePort(strconv.Itoa(service.Port)); err != nil {
			return nil, err
		}
	}
	return services, nil
}

func (m *App) webServicesList(state *mobileWebServices) {
	p := m.Pal
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !m.Connected {
		// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(tr("Connect to your desktop to view project web services.")).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted))
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !state.supported {
		if m.State.WebPorts {
			// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Update the desktop app to view runtime information for this conversation.")).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted), s.LineHeight(1.5))
		}
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if state.ref.SessionID != "" && state.Runtime != nil && state.Runtime.View.Notice != "" {
		// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(state.Runtime.View.Notice).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.LineHeight(1.5))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if state.Loading && len(state.Services) == 0 && state.Runtime == nil {
		ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Spinner()
			// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("Finding project web services…")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted))
		})
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if state.Err != "" {
		// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(state.Err).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted), s.LineHeight(1.5))
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(state.Services) == 0 {
		// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(map[bool]string{true: tr("No verified HTTP service for this conversation. Refresh or enter a port manually."), false: tr("No project HTTP services found. These candidates may belong to other conversations.")}[state.ref.SessionID != ""]).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted), s.LineHeight(1.5))
		return
	}
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup("", "", func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, service := range state.Services {
			if i > 0 {
				// TODO(mygo 1.0): settingsSeparator no longer takes a context: give the key to the element it makes with .Key
				m.settingsSeparator()
			}
			label := "http://" + net.JoinHostPort(textutil.FirstNonEmpty(service.Host, "localhost"), strconv.Itoa(service.Port))
			// TODO(mygo 1.0): settingsButton no longer takes a context: give the key to the element it makes with .Key
			m.settingsButton(tr("Open ")+label).Style(s.MinHeight(64), s.Gap(12)).Disabled(m.FilesCancel != nil).Children(func() {
				widgets.Icon("globe", 21, p.link)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Port ")+strconv.Itoa(service.Port)).Style(s.FontSize(m.Font(17)), s.FontWeight(600))
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(textutil.FirstNonEmpty(service.Process, tr("Web services"))+" · HTTP").Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
					if state.ref.SessionID == "" {
						// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(m.runtimeServiceOwner(service)).Style(s.FontSize(m.Font(12)), s.TextColor(p.muted), s.SingleLine(true), s.Ellipsis("…"))
					}
				})
				widgets.Icon("chevron-right", 14, p.muted)
			}).OnClick(func() {
				defer m.Refresh()
				m.openWebService(service)
			})
		}
	})
}

func (m *App) webServicesSupported() bool {
	if m.WebRef.SessionID != "" {
		return m.State.Runtime
	}
	return m.State.WebServices
}

func FetchPhoneRuntime(ctx context.Context, dial func(context.Context) (net.Conn, error), project string, ref model.ThreadRef) (tracker.ConversationRuntime, error) {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://desktop/"+phoneproto.ProjectFileID(project)+"/.miya-runtime?ref="+url.QueryEscape(ref.URL()), nil)
	if err != nil {
		return tracker.ConversationRuntime{}, err
	}
	response, err := client.Do(req)
	if err != nil {
		return tracker.ConversationRuntime{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return tracker.ConversationRuntime{}, errors.New(tr("Conversation runtime information unavailable"))
	}
	var result tracker.ConversationRuntime
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&result); err != nil {
		return result, err
	}
	if result.View.Key != tracker.KeyOf(ref) {
		return tracker.ConversationRuntime{}, errors.New(tr("Conversation runtime identity mismatch"))
	}
	for _, service := range result.Services {
		if service.Host == "" || !webservice.ValidHost(service.Host, service.RuntimeToken) || service.Port < 1 || service.Port > 65535 || service.RuntimeToken == "" {
			return tracker.ConversationRuntime{}, errors.New(tr("Invalid runtime service endpoint"))
		}
	}
	return result, nil
}

func (m *App) runtimeServiceOwner(service webservice.Service) string {
	if service.Owner == nil {
		return tr("Project candidate · Conversation ownership unconfirmed")
	}
	for _, project := range m.allPhoneProjects() {
		for _, thread := range project.Threads {
			if thread.ServerID == service.Owner.SessionID && model.ThreadAgent(thread) == service.Owner.Backend {
				return tr("From conversation: ") + thread.Title
			}
		}
	}
	return tr("Verified conversation service")
}

func (m *App) runtimeDetails(view rt.View) {
	p := m.Pal
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("Background tasks"), "", func() {
		if len(view.Tasks) == 0 {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(12, 16), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(map[bool]string{true: tr("No native background tasks"), false: tr("Native task list unconfirmed")}[view.TasksKnown]).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted))
			})
			return
		}
		for i, task := range view.Tasks {
			if i > 0 {
				// TODO(mygo 1.0): settingsSeparator no longer takes a context: give the key to the element it makes with .Key
				m.settingsSeparator()
			}
			ui.Column().Key("task-"+task.ID).Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(4)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(textutil.FirstNonEmpty(task.Description, tr("Background tasks"))).Style(s.FontSize(m.Font(16)), s.LineHeight(1.4))
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(widgets.RuntimeStatus(task.Status)+" · "+widgets.RuntimeKind(task.Kind)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
			})
		}
	})
	footer := ""
	if view.ObservedAt > 0 {
		footer = tr("Last verified ") + time.UnixMilli(view.ObservedAt).Local().Format("15:04:05")
	}
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("System process"), footer, func() {
		if len(view.Processes) == 0 {
			ui.Row().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(12, 16), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("No process identity available for verification")).Style(s.FontSize(m.Font(15)), s.TextColor(p.muted))
			})
		}
		for i, process := range view.Processes {
			if i > 0 {
				// TODO(mygo 1.0): settingsSeparator no longer takes a context: give the key to the element it makes with .Key
				m.settingsSeparator()
			}
			ui.Row().Key(fmt.Sprintf("proc-%d", i)).Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(10, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%s · PID %d", process.Name, process.Identity.PID).Style(s.FontSize(m.Font(15)), s.Grow(1), s.MinWidth(0))
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(widgets.RuntimeStatus(process.Status)).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.NoShrink(true))
			})
		}
		for i, endpoint := range view.Endpoints {
			if endpoint.Protocol == "http" {
				continue
			}
			if len(view.Processes) > 0 || i > 0 {
				// TODO(mygo 1.0): settingsSeparator no longer takes a context: give the key to the element it makes with .Key
				m.settingsSeparator()
			}
			ui.Row().Key(fmt.Sprintf("ep-%d", i)).Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(10, 16), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%s:%d · TCP", endpoint.Host, endpoint.Port).Style(s.FontSize(m.Font(14)), s.Font(widgets.MonoFont), s.TextColor(p.muted))
			})
		}
	})
}
