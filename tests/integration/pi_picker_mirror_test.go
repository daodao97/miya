package integration

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/provider"
	"miya/internal/controller"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	desktopui "miya/internal/ui"
)

func TestOpenPiPickerTracksProviderChanges(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c := controller.NewMirrorController()
	defer c.Cancel()
	c.Remote = svcclient.NewClosedClient()
	state := svcproto.State{
		Cwd: t.TempDir(), Locale: "en", PiBinary: "pi",
		AgentEnabled: map[string]bool{catalog.Pi: true},
		Providers: []provider.View{
			{ID: "old", Models: []string{"old-model"}},
			{ID: "new", Models: []string{"new-model", "other"}},
		},
		ProviderUse: map[string]string{catalog.Pi: "old"},
	}
	c.ApplyState(state)
	c.SetAgent(catalog.Pi)
	app := desktopui.NewChatAppWithController(c)
	tt := ui.NewTester(app.Render, 1180, 820)
	if err := tt.Click("Default · old-model"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	state.ProviderUse = map[string]string{catalog.Pi: "new"}
	c.ApplyState(state)
	tt.Frame()
	tt.Advance(time.Second)
	if !tt.HasText("Default · new-model") || tt.HasText("old-model") {
		t.Fatalf("picker after change: %q", tt.Texts())
	}
	if err := tt.Click("other"); err != nil {
		t.Fatal(err)
	}
	if got := c.CurrentAgentControls().Model(); got != "other" {
		t.Fatalf("selected model = %q", got)
	}
}
