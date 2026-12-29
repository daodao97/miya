package mobile

import (
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	phoneproxy "miya/internal/phone/proxy"
	webservice "miya/internal/runtime/web"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (m *App) openWebPort(port int) {
	m.openWebService(webservice.Service{Port: port})
}

func (m *App) openWebService(service webservice.Service) {
	m.openWebServiceAt(service, "")
}

func localWebCodeLink(code string) (string, bool) {
	link := strings.TrimSpace(code)
	_, _, ok := webservice.LocalLink(link)
	return link, ok
}

// path is where the in-app browser lands after the proxy's bootstrap page.
func (m *App) openWebServiceAt(service webservice.Service, path string) {
	if !m.Connected || m.Conn == nil || m.FilesCancel != nil || !m.State.WebPorts {
		return
	}
	proxy, err := phoneproxy.NewPhoneWebProxy(m.Conn, service.Port, service.Host, service.RuntimeToken)
	if err != nil {
		go mygo.Dialog.Message(mygo.MessageOptions{Parent: m.win, Title: tr("Unable to open web service"), Message: err.Error()})
		return
	}
	if path != "" && path != "/" {
		proxy.URL += "?path=" + url.QueryEscape(path)
	}
	m.openFileBrowser(proxy, tr("Unable to open web service"))
}

// Loopback links in messages name the desktop, not the phone, so they open
// through the paired tunnel instead of the phone's own browser.
func (m *App) openLocalWebLink(port int, path string) {
	switch {
	case !m.Connected || m.Conn == nil:
		m.SendErr = tr("Connect to your desktop to open web services.")
	case !m.State.WebPorts:
		m.SendErr = tr("Update Miya on your desktop first. If the background service is busy, it will update when idle.")
	default:
		m.openWebServiceAt(webservice.Service{Port: port}, path)
	}
}

func (m *App) webPage() {
	refreshDisabled := ui.NewSignal(true)
	ui.DynamicOn(func() bool {
		m.revision().Get()
		return m.WebDetails
	}, func(details bool) {
		title := tr("Web services")
		if details {
			title = tr("Background tasks")
		}
		m.navBar(navBarOptions{
			Path:          "/web",
			Title:         title,
			TrailingCount: 1,
			Trailing: func() {
				m.navAction("refresh-web", tr("Refresh web services"), "refresh").Disabled(refreshDisabled.Get).OnClick(func() {
					defer m.Refresh()
					m.clearWebServices()
				})
			},
		})
	})

	m.timedPageBody("settings-scroll", 24, func(after func(time.Duration)) {
		p := m.Pal
		active := m.Router().Path() == "/web"
		var state *mobileWebServices
		if active {
			state = m.ProjectWebServices()
			if state.ref.SessionID != "" {
				after(time.Second)
			}
		} else if m.WebServices != nil {
			state = m.WebServices
		} else {
			state = &mobileWebServices{Project: m.WebProject}
		}
		refreshDisabled.Set(!m.Connected || !state.supported || state.Loading)
		project := m.project(state.Project)
		scope := tr(" · Project overview")
		if state.ref.SessionID != "" {
			scope = tr(" · This conversation")
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(0, 4)).Children(func() {
			ui.Text(textutil.FirstNonEmpty(project.Name, tr("Current project"))).Style(widgets.DisplayTitle(m.Font(20)), s.Balance(false))
			ui.Text(strings.TrimPrefix(scope, " · ")).Style(s.FontSize(m.Font(14)), s.TextColor(p.muted))
		})
		if state.ref.SessionID != "" && state.runtimeSupported {
			tab := 0
			if m.WebDetails {
				tab = 1
			}
			m.mobileSegmented("web-tab", tr("Web services"), tab, false, func(next int) {
				m.WebDetails = next == 1
			}, tr("Web services"), tr("Background tasks"))
		}
		if m.WebDetails && state.Runtime != nil {
			m.runtimeDetails(state.Runtime.View)
		}
		m.webServicesList(state)
		if m.WebDetails {
			return
		}
		if !m.WebManual && state.supported {
			m.secondaryActionButton("manual-port", tr("Enter port manually"), false).OnClick(func() {
				defer m.Refresh()
				m.WebManual = true
			})
			return
		}
		m.settingsGroup(tr("Enter port manually"), tr("Enter the port of an HTTP service running on your computer, such as 3000, 5173, or 8080."), func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(12)).Children(func() {
				value := widgets.ValueSignal(&m.WebPort)
				input := m.mobileInputSignal("port", value, tr("Web port"), tr("For example, 3000"), true).Keyboard(ui.KeyboardNumber).Autocorrect(false).ReturnKey(ui.ReturnGo)
				input.Style(s.MinHeight(48), widgets.TabularNums)
				ui.DynamicOn(value.Get, func(text string) {
					if _, err := webservice.ParsePort(strings.TrimSpace(text)); text != "" && err != nil {
						ui.Text(tr("Enter a port number between 1 and 65535")).Role(ui.RoleAlert).Style(s.FontSize(m.Font(13)), s.TextColor(p.danger))
					}
				})
				if !m.Connected {
					ui.Text(tr("Connect to your desktop to open web services.")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
				} else if !m.State.WebPorts {
					ui.Text(tr("Update Miya on your desktop first. If the background service is busy, it will update when idle.")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.LineHeight(1.45))
				}
				target := func() int {
					if !m.Connected || !m.State.WebPorts || m.FilesCancel != nil {
						return 0
					}
					port, _ := webservice.ParsePort(strings.TrimSpace(value.Get()))
					return port
				}
				open := func() {
					if port := target(); port > 0 {
						m.openWebPort(port)
					}
				}
				m.primaryActionButton("open-web", tr("Open web service"), func() bool { return target() == 0 }).OnClick(open)
				input.OnSubmit(open)
			})
		})
	})
}
