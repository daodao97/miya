package mobile

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/widgets"
)

// mobileTextField supplies a visible paste action for the custom-drawn
// inputs, including when iOS does not offer its selection menu.
type mobileTextField struct {
	caret   int
	pending bool
}

func (f *mobileTextField) restore(input *ui.TextInputElement) {
	if f.pending {
		input.SetTextSelection(f.caret, f.caret)
		f.pending = false
	}
}

func (f *mobileTextField) paste(input *ui.TextInputElement, value *string, multiline bool) {
	c := ui.Current()
	if input.Composing() {
		return
	}
	text := strings.ReplaceAll(c.Clipboard().Text(), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if !multiline {
		text = strings.ReplaceAll(text, "\n", "")
	}
	if text == "" {
		return
	}
	start, end := input.TextSelection()
	input.ReplaceText(start, end, text)
	input.Focus()

}

func (m *App) taskStatus(threadID int) {
	current := func() (model.Thread, bool) {
		m.revision().Get()
		t := m.Viewer.Current()
		return t, len(m.ApprovalsFor(t.ServerID)) > 0
	}
	p := m.Pal
	widgets.TaskStatusBar(current, widgets.TaskPalette{Surface: p.surface, Border: p.line, Ink: p.ink, Muted: p.muted}, func(id, action string) {
		if m.Conn == nil || !m.Connected {
			m.SendErr = tr("Not connected to desktop")
			return
		}
		r := m.ThreadRequest("task", threadID)
		r.Text = id + " " + action
		go m.Conn.Send(r)
	})
}
