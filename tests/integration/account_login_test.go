package integration

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/agent/login"
	"miya/internal/agent/profile"
	"miya/internal/controller"
	desktopui "miya/internal/ui"
	"miya/internal/widgets"
	"miya/locales"
)

func TestNativeLoginCardsShowProviderSpecificCodeDirection(t *testing.T) {
	t.Cleanup(func() { locales.SetCurrent("en") })
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	for _, language := range []string{"en", "zh-Hans"} {
		locales.SetCurrent(language)
		for _, dark := range []bool{false, true} {
			widgets.ApplyDesktopPalette(dark)
			codex := desktopui.AccountLoginUI{State: login.State{Agent: "codex", Method: "device", Phase: "waiting", Challenge: login.Challenge{URL: "https://auth.openai.com/codex/device", UserCode: "ABCD-1234"}}}
			claude := desktopui.AccountLoginUI{State: login.State{Agent: "claude", Method: "browser", Phase: "waiting", Challenge: login.Challenge{URL: "https://claude.ai/oauth/authorize?state=fixture-state"}}}
			last := ""
			tt := ui.NewTester(func() {

				ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(16)).Children(func() {
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					desktopui.NativeLoginCard("codex", &codex, func(action string) { last = "codex:" + action })
					desktopui.NativeLoginCard("claude", &claude, func(action string) { last = "claude:" + action })
				})
			}, 720, 820)
			tt.SetDark(dark)
			copyCode := locales.TextIn(language, "Copy device code")
			if err := tt.Click(copyCode); err != nil {
				t.Fatal(err)
			}
			if tt.Clipboard() != "ABCD-1234" {
				t.Fatal("device code not copied")
			}
			wantTip := locales.TextIn(language, "Enable device code sign-in for Codex, Excel, PowerPoint, and Word in ChatGPT security settings.")
			if !tt.HasText(wantTip) {
				t.Fatalf("missing Codex security settings tip %q in %q", wantTip, tt.Texts())
			}
			const securityURL = "https://chatgpt.com/settings/security#security-device-code-sign-in"
			if _, ok := tt.Find(securityURL); !ok {
				t.Fatalf("missing Codex security settings link in %q", tt.Texts())
			}
			if err := tt.Click(locales.TextIn(language, "Copy ChatGPT security settings link")); err != nil {
				t.Fatal(err)
			}
			if tt.Clipboard() != securityURL {
				t.Fatalf("security settings link not copied: got %q", tt.Clipboard())
			}
			if _, ok := tt.Find(fmt.Sprintf(locales.TextIn(language, "%s authorization code"), "Claude Code")); !ok {
				t.Fatal("manual-code field missing")
			}
			if err := tt.Click(locales.TextIn(language, "Submit code")); err == nil && last != "" {
				t.Fatal("empty authorization code submitted")
			}
			if err := tt.Click(fmt.Sprintf(locales.TextIn(language, "Check %s sign-in"), "Codex")); err != nil {
				t.Fatal(err)
			}
			if last != "codex:check" {
				t.Fatal("status check went to wrong provider")
			}
			suffix := "light"
			if dark {
				suffix = "dark"
			}
			saveUsageImage(t, tt, "native-login-"+language+"-"+suffix)

			idleSignedOut := desktopui.AccountLoginUI{State: login.State{Agent: "codex", Method: "device", Identity: &login.Identity{LoggedIn: false}}}
			idleSignedIn := desktopui.AccountLoginUI{State: login.State{Agent: "codex", Method: "device", Identity: &login.Identity{LoggedIn: true, Email: "dev1@example.com", Plan: "plus", Method: "chatgpt"}}}
			idleTester := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(16)).Children(func() {
					desktopui.NativeLoginCard("codex", &idleSignedOut, func(string) {})
					desktopui.NativeLoginCard("codex", &idleSignedIn, func(string) {})
				})
			}, 720, 520)
			idleTester.SetDark(dark)
			if !idleTester.HasText(wantTip) {
				t.Fatalf("missing security settings tip on signed-out Codex card")
			}
			saveUsageImage(t, idleTester, "native-login-idle-"+language+"-"+suffix)

			signedInOnly := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20)).Children(func() {
					desktopui.NativeLoginCard("codex", &idleSignedIn, func(string) {})
				})
			}, 720, 300)
			signedInOnly.SetDark(dark)
			if signedInOnly.HasText(wantTip) {
				t.Fatalf("signed-in idle Codex card should hide prerequisite security settings tip")
			}
		}
	}
}

func TestAccountTabHasLocalNativeLoginEntryPoints(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	app, tt := testApp(t)
	cc := app.C.(*controller.Controller)
	if _, err := cc.SaveProfile(profile.Edit{
		ID:       profile.LegacyID(catalog.Codex),
		Agent:    catalog.Codex,
		Name:     "Codex",
		AuthMode: profile.AuthNative,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cc.SaveProfile(profile.Edit{
		ID:       profile.LegacyID(catalog.Claude),
		Agent:    catalog.Claude,
		Name:     "Claude Code",
		AuthMode: profile.AuthNative,
	}); err != nil {
		t.Fatal(err)
	}
	app.Section, app.SettingsTab = "Settings", desktopui.AccountSettingsTab
	app.Refresh()
	tt.Frame()
	for _, label := range []string{"Official accounts", "Codex", "Claude Code", "Manage in Profiles"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("missing account overview entry %q in %q", label, tt.Texts())
		}
	}
	// Clicking Manage in Profiles jumps to Agents → Profiles and opens Official CLI sign-in.
	if err := tt.Click("Manage in Profiles"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"Official CLI sign-in", "Sign in to Codex", "Check Codex sign-in", "https://chatgpt.com/settings/security#security-device-code-sign-in"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("missing Codex profile login entry %q in %q", label, tt.Texts())
		}
	}
}
