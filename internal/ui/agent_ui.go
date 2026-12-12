package desktopui

import (
	"miya/internal/agentui"
	conversation "miya/internal/chat/view"
	svcproto "miya/internal/service/protocol"
)

func (app *App) agentPages() *conversation.AgentPages {
	return &conversation.AgentPages{
		Connection: func() any { return app.C.State().Remote },
		Window:     app.hostWindow,
		Dark:       func() bool { app.track(); return app.wantsDark() },
		List: func() []agentui.Meta {
			app.track()
			if app.Section != "" {
				return nil
			}
			st := app.C.State()
			return agentui.ForThread(st.AgentUIs, st.ReferenceSource, app.C.Current())
		},
		Call: func() conversation.PageCall {
			client := app.C.State().Remote
			return func(q agentui.Request) (agentui.Reply, error) {
				var reply agentui.Reply
				if client == nil {
					return reply, svcproto.ErrClosed
				}
				err := client.Call("agentUI", q, &reply)
				return reply, err
			}
		},
	}
}
