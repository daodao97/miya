package integrations

import (
	"context"

	agylogin "miya/internal/agent/antigravity/login"
	"miya/internal/agent/catalog"
	claudelogin "miya/internal/agent/claude/login"
	codexlogin "miya/internal/agent/codex/login"
	codexnative "miya/internal/agent/codex/native"
	"miya/internal/agent/login"
)

func Logins(ctx context.Context) *login.Manager {
	return login.New(ctx, map[string]login.Provider{
		"claude":            claudelogin.Provider{},
		"codex":             codexlogin.Provider{},
		catalog.Antigravity: agylogin.Provider{},
	})
}

func SetLoginClient(m *login.Manager, client *codexnative.Client) {
	if client != nil {
		select {
		case <-client.Done():
			client = nil
		default:
		}
	}
	m.SetProvider("codex", codexlogin.Provider{Client: client})
}
