//go:build !ios && !android

package desktopui

import (
	"net"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPanelTerminalInputSourceFollowsFocus(t *testing.T) {
	conn, peer := net.Pipe()
	t.Cleanup(func() { peer.Close() })
	term, err := terminal.New(terminal.Options{Conn: conn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })

	s := &PanelSurface{Id: 1, Term: term}
	var input terminalInputSession
	switches, restores := 0, 0
	alreadyEnglish := false
	selectSource := func() func() {
		switches++
		if alreadyEnglish {
			return nil
		}
		return func() { restores++ }
	}
	showTerminal := false
	tester := ui.NewTester(func() {
		input.surface = nil
		ui.Box().Key("composer").Style(style.Width(100), style.Height(20)).Focusable().Label("Composer")
		if showTerminal {
			// TODO(mygo 1.0): panelTerminalView no longer takes a context: give the key to the element it makes with .Key
			panelTerminalView(s, &input)
		}
		input.update(selectSource)
	}, 360, 200)
	tester.SetWindowActive(false)
	showTerminal = true
	tester.Frame()
	if switches != 0 {
		t.Fatal("a terminal in an inactive window switched the input source")
	}

	tester.SetFocused(false)
	tester.SetWindowActive(true)
	if switches != 0 {
		t.Fatal("an unfocused terminal switched the input source")
	}

	tester.SetFocused(true)
	if switches != 1 {
		t.Fatal("an active, focused terminal did not switch the input source")
	}
	tester.Frame()
	if switches != 1 || restores != 0 {
		t.Fatal("redrawing the focused terminal changed its input source")
	}
	if err := tester.Click("Composer"); err != nil {
		t.Fatal(err)
	}
	if restores != 1 {
		t.Fatal("moving focus to the composer did not restore the previous input source")
	}
	if err := tester.Click("Terminal"); err != nil {
		t.Fatal(err)
	}
	if switches != 2 || restores != 1 {
		t.Fatal("refocusing the same terminal did not switch the input source again")
	}
	showTerminal = false
	tester.Frame()
	if restores != 2 {
		t.Fatal("removing the focused terminal did not restore the previous input source")
	}

	s = &PanelSurface{Id: 2, Term: term, suppressFocus: true}
	showTerminal = true
	tester.Frame()
	if switches != 2 {
		t.Fatal("opening a terminal without focus switched the input source")
	}
	alreadyEnglish = true
	if err := tester.Click("Terminal"); err != nil {
		t.Fatal(err)
	}
	if switches != 3 {
		t.Fatal("manually focusing the terminal did not check its input source")
	}
	tester.Frame()
	if switches != 3 || restores != 2 {
		t.Fatal("redrawing a terminal that started in English checked its input source again")
	}
}
