package integration

import (
	"testing"

	"miya/internal/agent/catalog"
	"miya/internal/controller"
)

func TestDesktopComposerHidesAgentsWithoutAccounts(t *testing.T) {
	app, tt := testApp(t)
	c := app.C.(*controller.Controller)
	c.AgentAccounts = map[string]bool{catalog.Claude: true}
	app.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Message Claude Code"); !ok {
		t.Fatal("authorized agent did not replace the previous selection")
	}
	if _, ok := tt.Find("Message Codex"); ok {
		t.Fatal("the previous, unauthorized agent is still in the composer")
	}
	c.AgentAccounts = map[string]bool{}
	app.Refresh()
	tt.Frame()
	if _, ok := tt.Find("Sign in to an agent"); !ok {
		t.Fatal("the composer did not show the sign-in action")
	}
	if _, ok := tt.Find("Message Claude Code"); ok {
		t.Fatal("the signed-out agent is still in the composer")
	}
}
