package desktopui

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	webservice "miya/internal/runtime/web"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

func (app *App) runtimeSurface(p *panelState, s *PanelSurface) {
	widgets.TimedView(app.track, func(after func(time.Duration)) {
		ref := app.C.ThreadRef(app.C.Current())
		if s.RuntimeRef != ref {
			s.RuntimeRef = ref
			s.RuntimeData = nil
			s.RuntimeAt = time.Time{}
			s.runtimeLoading = false
			s.runtimeErr = ""
		}
		if !ref.Valid() {
			panelMessage(tr("Background tasks"), tr("Send a message to start a conversation and view runtime information"))
			return
		}
		if !s.runtimeLoading && time.Since(s.RuntimeAt) > 5*time.Second {
			app.loadRuntimeSurface(s, ref)
		}
		// TODO(mygo 1.0): after(d) asked for a frame later; after(d, fn) runs fn then (returning a cancel func): change state in fn
		after(time.Second)
		panelBar(func() {
			ui.Text(tr("Background activity")).Style(style.FontSize(12), style.Grow(1))
			widgets.ToolButton("refresh", tr("Refresh runtime information")).Disabled(s.runtimeLoading).OnClick(func() {
				defer app.Bump()
				s.RuntimeAt = time.Time{}
			})
		})
		ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(12)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.runtimeLoading && s.RuntimeData == nil {
					ui.Spinner()
					return
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.runtimeErr != "" {
					ui.Text(s.runtimeErr).Style(style.FontSize(12), style.TextColor(widgets.Danger))
				}
				if s.RuntimeData == nil {
					return
				}
				view := s.RuntimeData.View
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if view.Notice != "" {
					ui.Text(view.Notice).Style(style.FontSize(12), style.TextColor(widgets.Muted), style.LineHeight(1.5))
				}
				ui.Text(tr("Background tasks")).Style(style.FontWeight(600))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(view.Tasks) == 0 {
					ui.Text(map[bool]string{true: tr("No native background tasks"), false: tr("Native task list unconfirmed")}[view.TasksKnown]).Style(style.FontSize(12), style.TextColor(widgets.Muted))
				}
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, task := range view.Tasks {
					ui.Column().Key("task-"+task.ID).Style(style.Width(style.Fill), style.Padding(12), style.Gap(6), style.Radius(8), style.Background(widgets.Panel)).Children(func() {
						ui.Text(textutil.FirstNonEmpty(task.Description, tr("Background tasks"))).Style(style.FontSize(12), style.LineHeight(1.4))
						ui.Text(widgets.RuntimeStatus(task.Status)+" · "+widgets.RuntimeKind(task.Kind)).Style(style.FontSize(11), style.TextColor(widgets.Muted))
					})
				}
				ui.Text(tr("System process")).Style(style.FontWeight(600))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(view.Processes) == 0 {
					ui.Text(tr("No process identity available for verification")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
				}
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, process := range view.Processes {
					ui.Textf("%s · PID %d · %s", process.Name, process.Identity.PID, widgets.RuntimeStatus(process.Status)).Style(style.FontSize(12), style.TextColor(widgets.Muted))
				}
				ui.Text(tr("Web services")).Style(style.FontWeight(600))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(s.RuntimeData.Services) == 0 {
					ui.Text(tr("No verified HTTP service for this conversation")).Style(style.FontSize(12), style.TextColor(widgets.Muted))
				}
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, service := range s.RuntimeData.Services {
					ui.Button(fmt.Sprintf(tr("Open port %d"), service.Port)).Style(style.Width(style.Fill), style.MinHeight(40)).OnClick(func() {
						defer app.Bump()
						app.openRuntimeService(p, s, ref, service)
					})
				}
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, endpoint := range view.Endpoints {
					if endpoint.Protocol != "http" {
						ui.Textf("%s:%d · TCP", endpoint.Host, endpoint.Port).Style(style.FontSize(11), style.TextColor(widgets.Muted))
					}
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if view.ObservedAt > 0 {
					ui.Text(tr("Last verified ")+time.UnixMilli(view.ObservedAt).Local().Format("15:04:05")).Style(style.FontSize(11), style.TextColor(widgets.Muted))
				}
			})
		})
	})
}

func (app *App) loadRuntimeSurface(s *PanelSurface, ref model.ThreadRef) {
	s.runtimeLoading = true
	started := time.Now()
	s.RuntimeAt = started
	project := app.C.ThreadWorkspace(app.C.Current().ID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		result, err := app.C.ReadRuntime(ctx, ref, project)
		uiruntime.RunOnMain(func() {
			if s.closed || s.RuntimeRef != ref || s.RuntimeAt != started {
				return
			}
			defer app.Bump()
			s.runtimeLoading = false
			s.runtimeErr = ""
			if err != nil {
				s.runtimeErr = err.Error()
				if s.RuntimeData != nil {
					widgets.RuntimeObservationLost(s.RuntimeData)
				}
			} else {
				s.RuntimeData = &result
			}
		})
	}()
}

func (app *App) openRuntimeService(p *panelState, s *PanelSurface, ref model.ThreadRef, service webservice.Service) {
	cl := app.C.State().Remote
	go func() {
		var err error
		if cl != nil {
			err = cl.Call("runtimeValidate", service, nil)
		} else {
			err = app.C.Runtimes().ValidateToken(context.Background(), service.RuntimeToken, service.Host, service.Port)
		}
		uiruntime.RunOnMain(func() {
			if s.closed || s.RuntimeRef != ref || app.C.ThreadRef(app.C.Current()) != ref {
				return
			}
			if err != nil {
				s.runtimeErr = err.Error()
				app.Bump()
				return
			}
			app.openSurface(p, surfaceBrowser)
			browser := p.Surfaces[p.Active]
			browser.address = "http://" + net.JoinHostPort(service.Host, strconv.Itoa(service.Port)) + "/"
			if app.C.RemoteHost() {
				browser.loaded = browser.address
				app.navigateRemoteBrowser(browser, browser.address, service)
				return
			}
			app.navigate(browser)
		})
	}()
}
