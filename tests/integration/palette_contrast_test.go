package integration

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

// WCAG relative luminance, computed from the actual resolved sRGB tokens.
func textContrast(a, b s.Color) float64 {
	linear := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= .04045 {
			return x / 12.92
		}
		return math.Pow((x+.055)/1.055, 2.4)
	}
	luminance := func(c s.Color) float64 {
		return .2126*linear(c.R) + .7152*linear(c.G) + .0722*linear(c.B)
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + .05) / (min(x, y) + .05)
}

func TestInterfaceTextContrast(t *testing.T) {
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
	check := func(theme *ui.Theme, label string, fg, bg s.Color) {
		t.Helper()
		a, b := theme.Resolve(fg), theme.Resolve(bg)
		if ratio := textContrast(a, b); ratio < 4.5 {
			t.Errorf("%s (dark=%t) contrast %.2f:1, want at least 4.5:1, fg=%v bg=%v", label, theme.Dark, ratio, a, b)
		}
	}
	for _, dark := range []bool{false, true} {
		desktop := widgets.ApplyDesktopPalette(dark)
		for _, bg := range []s.Color{widgets.Canvas, widgets.Side, widgets.Panel, widgets.Subtle, widgets.Chosen} {
			check(desktop, "caption", widgets.Faint, bg)
			check(desktop, "secondary label", widgets.Muted, bg)
		}
		check(desktop, "active tab", widgets.LinkInk, widgets.NavigationSelection.Over(widgets.Canvas))
		phone := testMobileApp()
		phone.ApplyPalette(dark)
		for _, theme := range []*ui.Theme{desktop, phone.View.Theme} {
			check(theme, "button", theme.AccentText, theme.Accent)
			check(theme, "button hover", theme.AccentText, theme.AccentHover)
			check(theme, "button pressed", theme.AccentText, theme.AccentPressed)
			for _, bg := range []s.Color{theme.Background, theme.Surface} {
				check(theme, "label", theme.Text, bg)
				check(theme, "secondary label", theme.TextMuted, bg)
				check(theme, "link", widgets.LinkInk, bg)
				check(theme, "secondary action", widgets.LinkInk, widgets.NavigationSelection.Over(bg))
				for _, fg := range []s.Color{theme.Success, theme.Danger, theme.Warning, theme.Resolve(widgets.LinkInk)} {
					check(theme, "status on tint", fg, fg.Alpha(.14).Over(bg))
				}
			}
		}
	}
}
