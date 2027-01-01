package desktopui

import (
	"runtime"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

const (
	computersWidth  = 530
	computersHeight = 270
)

// On macOS MyGo presents a modal child with beginSheet. AppKit owns the
// window corners, shadow, dimming and presentation/dismissal animation.
func (p *computerManager) presentSheet() {
	if runtime.GOOS != "darwin" || p.app.Mobile {
		return
	}
	parent := p.app.hostWindow()
	if parent == nil || parent.IsDestroyed() {
		return
	}
	w := mygo.NewWindow(p.sheetOptions(parent))
	p.closeSheet = w.Close
	remove := uiruntime.AddCompanionWindow(w)
	w.OnClosed(func() {
		remove()
		p.closeSheet = nil
		p.close()
	})
}

func (p *computerManager) sheetOptions(parent *mygo.Window) mygo.WindowOptions {
	return mygo.WindowOptions{
		Parent:            parent,
		Modal:             true,
		Title:             tr("Paired computers"),
		Width:             computersWidth,
		Height:            computersHeight,
		UseContentSize:    true,
		TitleBarStyle:     mygo.TitleBarHidden,
		HideWindowButtons: true,
		DisableResize:     true,
		DisableFullScreen: true,
		Vibrancy:          mygo.VibrancySheet,
		BackgroundColor:   windowBackground(p.app),
		Content:           ui.View(p.renderSheet),
	}
}

func (p *computerManager) renderSheet() {
	c := ui.Current()
	widgets.UseInterfaceLanguage()
	p.app.bindWindowTheme(c)
	c.Root().Role(ui.RoleDialog).Label(tr("Paired computers")).Style(s.Direction(s.Vertical), s.Background(func() s.Color {
		if c.Vibrancy().Get() && !c.Preferences().ReduceTransparency {
			return s.Transparent
		}
		return computerSurface()
	})).Children(p.content)
}
