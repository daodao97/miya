package desktopui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/quota"
)

func TestAntigravitySubscriptionCardShowsPlanAndEmail(t *testing.T) {
	app := &App{Usage: &DesktopUsage{Readings: []quota.Reading{{
		Agent: catalog.Antigravity, Account: "active@example.invalid", Plan: "Google AI Ultra",
		SignedIn: true, Windows: []quota.Window{{Name: "7 days", Used: 24}},
	}}}}
	tester := ui.NewTester(func() { app.subscriptionUsageCard(catalog.Antigravity) }, 700, 400)
	for _, label := range []string{"Antigravity", "Google AI Ultra", "active@example.invalid", "7 days"} {
		if !tester.HasText(label) {
			t.Errorf("missing %q in %q", label, tester.Texts())
		}
	}
}
