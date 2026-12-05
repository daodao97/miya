package mobile

import (
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	phoneproxy "miya/internal/phone/proxy"
	webservice "miya/internal/runtime/web"
	"miya/internal/textutil"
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

func (m *App) webPage(c *ui.Context) {
	p := m.Pal
	state := m.ProjectWebServices()
	if state.ref.SessionID != "" {
		c.After(time.Second)
	}
	title := tr("Web services")
	if m.WebDetails {
		title = tr("Background tasks")
	}
	m.navBar(c, navBarOptions{
		Path:          "/web",
		Title:         title,
		TrailingCount: 1,
		Trailing: func() {
			if m.navAction(c, "refresh-web", tr("Refresh web services"), "refresh").Disabled(!m.Connected || !state.supported || state.Loading).Clicked() {
				m.clearWebServices()
			}
		},
	})
	m.settingsBody(c, func() {
		project := m.project(state.Project)
		projectHeading := textutil.FirstNonEmpty(project.Name, tr("Current project")) + map[bool]string{true: tr(" · This conversation"), false: tr(" · Project overview")}[state.ref.SessionID != ""]
		ui.Text(c, projectHeading).FontSize(m.Font(20)).FontWeight(600).PaddingX(4).Wrap()
		if state.ref.SessionID != "" && state.runtimeSupported {
			tab := 0
			if m.WebDetails {
				tab = 1
			}
			if next, changed := m.mobileSegmented(c, "web-tab", tr("Web services"), tab, false, tr("Web services"), tr("Background tasks")); changed {
				m.WebDetails = next == 1
			}
		}
		if m.WebDetails && state.Runtime != nil {
			m.runtimeDetails(c, state.Runtime.View)
		}
		m.webServicesList(c, state)
		if m.WebDetails {
			return
		}
		if !m.WebManual && state.supported {
			if m.secondaryActionButton(c, "manual-port", tr("Enter port manually"), false).Clicked() {
				m.WebManual = true
			}
			return
		}
		m.settingsGroup(c.Key("manual-group"), tr("Enter port manually"), tr("Enter the port of an HTTP service running on your computer, such as 3000, 5173, or 8080."), func() {
			ui.Column(c).FillWidth().Padding(12, 16).Gap(12).Children(func() {
				input := m.mobileInput(c, "port", &m.WebPort, tr("Web port"), tr("For example, 3000"), true).
					MinHeight(48).Keyboard(ui.KeyboardNumber).Autocorrect(false).ReturnKey(ui.ReturnGo)
				port, err := webservice.ParsePort(strings.TrimSpace(m.WebPort))
				if m.WebPort != "" && err != nil {
					ui.Text(c, err.Error()).FontSize(m.Font(13)).TextColor(p.danger)
				}
				if !m.Connected {
					ui.Text(c, tr("Connect to your desktop to open web services.")).FontSize(m.Font(13)).TextColor(p.muted)
				} else if !m.State.WebPorts {
					ui.Text(c, tr("Update Miya on your desktop first. If the background service is busy, it will update when idle.")).FontSize(m.Font(13)).TextColor(p.muted).LineHeight(1.45)
				}
				canOpen := err == nil && m.Connected && m.State.WebPorts && m.FilesCancel == nil
				if (m.primaryActionButton(c, "open-web", tr("Open web service"), !canOpen).Clicked() || input.Submitted()) && canOpen {
					m.openWebPort(port)
				}
			})
		})
	})
}
