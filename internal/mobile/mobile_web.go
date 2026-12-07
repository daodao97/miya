package mobile

import (
	"miya/internal/widgets"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

func (m *App) webPage() {
	widgets.TimedView(func() { m.revision().Get() }, func(after func(time.Duration)) {

		p := m.Pal
		state := m.ProjectWebServices()
		if state.ref.SessionID != "" {
			// TODO(mygo 1.0): after(d) asked for a frame later; after(d, fn) runs fn then (returning a cancel func): change state in fn
			after(time.Second)
		}
		title := tr("Web services")
		if m.WebDetails {
			title = tr("Background tasks")
		}
		m.navBar(navBarOptions{
			Path:          "/web",
			Title:         title,
			TrailingCount: 1,
			Trailing: func() {
				m.navAction("refresh-web", tr("Refresh web services"), "refresh").Disabled(!m.Connected || !state.supported || state.Loading).OnClick(func() {
					defer m.Refresh()
					m.clearWebServices()
				})
			},
		})
		m.settingsBody(func() {
			project := m.project(state.Project)
			projectHeading := textutil.FirstNonEmpty(project.Name, tr("Current project")) + map[bool]string{true: tr(" · This conversation"), false: tr(" · Project overview")}[state.ref.SessionID != ""]
			// TODO(mygo 1.0): .FontSize(m.Font(20)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(projectHeading).Style(s.FontSize(m.Font(20)), s.FontWeight(600), s.Padding(0, 4, 0, 4))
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
				// TODO(mygo 1.0): this handler changes m.WebManual, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				m.secondaryActionButton("manual-port", tr("Enter port manually"), false).OnClick(func() {
					defer m.Refresh()
					m.WebManual = true
				})
				return
			}
			// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
			m.settingsGroup(tr("Enter port manually"), tr("Enter the port of an HTTP service running on your computer, such as 3000, 5173, or 8080."), func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(12)).Children(func() {
					input := m.mobileInput("port", &m.WebPort, tr("Web port"), tr("For example, 3000"), true).Keyboard(ui.KeyboardNumber).Autocorrect(false).ReturnKey(ui.ReturnGo)
					input.Style(s.MinHeight(48))
					port, err := webservice.ParsePort(strings.TrimSpace(m.WebPort))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if m.WebPort != "" && err != nil {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(err.Error()).Style(s.FontSize(m.Font(13)), s.TextColor(p.danger))
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if !m.Connected {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Connect to your desktop to open web services.")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted))
					} else if !m.State.WebPorts {
						// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Update Miya on your desktop first. If the background service is busy, it will update when idle.")).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.LineHeight(1.45))
					}
					canOpen := err == nil && m.Connected && m.State.WebPorts && m.FilesCancel == nil
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					{
						onActivate := func() {
							if canOpen {
								m.openWebPort(port)
							}
						}
						m.primaryActionButton("open-web", tr("Open web service"), !canOpen).OnClick(onActivate)
						input.OnSubmit(onActivate)
					}
				})
			})
		})
	})
}
