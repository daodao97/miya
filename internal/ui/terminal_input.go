package desktopui

import "github.com/egoist/mygo/ui"

type terminalInputSession struct {
	view    ui.Element
	surface *PanelSurface // The terminal rendered in the current pass, if any.
	focused *PanelSurface
	restore func()
}

func (s *terminalInputSession) update(selectSource func() func()) {
	c := ui.Current()
	var focused *PanelSurface
	if s.surface != nil && c.WindowActive().Get() && s.view.Valid() && s.view.Focused() {
		focused = s.surface
	}
	if focused == s.focused {
		return
	}
	s.leave()
	if focused != nil {
		s.focused = focused
		s.restore = selectSource()
	}
}

func (s *terminalInputSession) leave() {
	s.focused = nil
	if restore := s.restore; restore != nil {
		s.restore = nil
		restore()
	}
}
