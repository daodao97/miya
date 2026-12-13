//go:build !ios

package view

import (
	"errors"

	"github.com/egoist/mygo"

	"miya/internal/agentui/sandbox"
)

type pageWebView = mygo.WebView

func newPageWebView(w *mygo.Window, srv *sandbox.Server, background string, fail func(error)) (*pageWebView, error) {
	web, err := w.NewWebView(mygo.WebViewOptions{BackgroundColor: background, Page: mygo.PageOptions{Untrusted: true, Session: mygo.NewEphemeralSession()}})
	if err != nil {
		return nil, err
	}
	web.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e.URL != srv.URL {
			e.PreventDefault()
		}
	})
	web.Page().OnDidFailLoad(func(e *mygo.LoadError) { fail(errors.New(e.Description)) })
	if err := web.Page().LoadURL(srv.URL); err != nil {
		web.Destroy()
		return nil, err
	}
	return web, nil
}
