package desktopui

import "github.com/egoist/mygo/ui"

type terminalInputSession struct {
	focused ui.Element
	restore func()
}

func (s *terminalInputSession) follow(view ui.Element, selectSource func() func()) {
	active := ui.Current().WindowActive()
	leaveView := func() {
		if s.focused == view {
			s.leave()
		}
	}
	ui.OnCleanup(leaveView)
	ui.Effect(func() {
		if !active.Get() || !view.Focused() {
			leaveView()
			return
		}
		if s.focused == view {
			return
		}
		s.leave()
		s.focused = view
		s.restore = selectSource()
	})
}

func (s *terminalInputSession) leave() {
	s.focused = ui.Element{}
	if restore := s.restore; restore != nil {
		s.restore = nil
		restore()
	}
}
