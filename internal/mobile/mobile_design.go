package mobile

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

// Unified iOS HIG corner radii and metrics for mobile pages.
const (
	mobileRadiusControl float32 = 10
	mobileRadiusGroup   float32 = 12
	mobileRadiusCard    float32 = 14
	mobileNavHeight     float32 = 64
)

// mobileGroupedPage reports whether path uses iOS Inset Grouped List styling
// (systemGroupedBackground with elevated card groups).
func mobileGroupedPage(path string) bool {
	if mobileSettingsPage(path) {
		return true
	}
	switch path {
	case "/desktops", "/bots", "/automations", "/automation", "/automation/new", "/web", "/memory", "/approval":
		return true
	}
	return false
}

// mobileNavBar draws the unified iOS-style navigation bar across all mobile
// pages: consistent height, symmetric leading/trailing button chrome, centered
// 17pt Semibold title, and a subtle hairline separator when appropriate.
type navBarOptions struct {
	Path          string
	Title         string
	Subtitle      string
	SubtitleView  func()
	TrailingCount int
	Trailing      func()
	Divider       bool
}

func (m *App) navBar(o navBarOptions) {
	p := m.Pal
	prevPath := m.activeNavPath
	m.activeNavPath = o.Path
	defer func() { m.activeNavPath = prevPath }()
	trailingSlots := max(1, o.TrailingCount)
	slotWidth := float32(trailingSlots)*44 + float32(max(0, trailingSlots-1))*8
	ui.Column().Key("nav-bar").Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinHeight(mobileNavHeight), style.Padding(0, 12), style.Gap(10), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .MinWidth(slotWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key("nav-leading").Style(style.MinWidth(slotWidth), style.Align(style.Center), style.Justify(style.Start)).Children(func() {
				m.navigationBack(o.Path)
			})
			ui.Column().Key("nav-title").Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(2)).Children(func() {
				// TODO(mygo 1.0): .FontSize(min(m.Font(16), 22)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				title := ui.Text(o.Title).Style(style.FontSize(min(m.Font(16), 22)), style.FontWeight(600), style.TextAlign(style.Center), style.Ellipsis("…")).ContentTransition(ui.ContentTransition{})
				if o.Subtitle != "" || o.SubtitleView != nil {
					// TODO(mygo 1.0): .SingleLine is an attribute now: put s.SingleLine(…) in the element's Style, given a signal or a function of the state
					title.SingleLine()
				} else {
					// TODO(mygo 1.0): .MaxLines is an attribute now: put s.MaxLines(…) in the element's Style, given a signal or a function of the state
					title.MaxLines(2)
				}
				if o.SubtitleView != nil {
					o.SubtitleView()
				} else if o.Subtitle != "" {
					// TODO(mygo 1.0): .FontSize(min(m.Font(12), 15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(o.Subtitle).Style(style.FontSize(min(m.Font(12), 15)), style.TextColor(p.muted), style.TextAlign(style.Center), style.SingleLine(true), style.Ellipsis("…")).ContentTransition(ui.ContentTransition{})
				}
			})
			// TODO(mygo 1.0): .MinWidth(slotWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key("nav-trailing").Style(style.MinWidth(slotWidth), style.Gap(8), style.Align(style.Center), style.Justify(style.End)).Children(func() {
				if o.Trailing != nil {
					o.Trailing()
				}
			})
		})
		if o.Divider {
			// TODO(mygo 1.0): hairline no longer takes a context: give the key to the element it makes with .Key
			m.hairline()
		}
	})
}

func (m *App) navCircleSurface(path string) style.Color {
	if path == "" {
		path = m.activeNavPath
	}
	if mobileGroupedPage(path) {
		return m.groupedSurface()
	}
	return m.composerSurface()
}

// navAction is an iOS-style floating circular navigation bar button (44×44,
// tactile spring press, matching the bottom floating composer chrome).
func (m *App) navAction(key, label, glyph string) ui.Element {
	return m.navCircle(key, label, glyph, 20, m.activeNavPath)
}

func (m *App) navCircle(key, label, glyph string, size float32, path string) ui.Element {
	// TODO(mygo 1.0): phoneCard no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .Background(m.navCircleSurface(path)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(m.composerEdge()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
	b := m.phoneCard().Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Background(m.navCircleSurface(path)), style.BorderWidth(0.5), style.BorderColor(m.composerEdge()), style.Justify(style.Center)).Label(label)
	if !m.Dark {
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(…) in the element's Style, given a signal or a function of the state
		b.Shadow(0, 2, 8, 0, style.RGBA(0, 0, 0, 0.06))
	}
	b.Children(func() { widgets.Icon(glyph, size, m.Pal.ink) })
	return b
}

// navActionTinted is a transparent inline 44×44 icon button for rows, search
// fields, and drawer headers where a floating circle would compete with chrome.
func (m *App) navActionTinted(key, label, glyph string, size float32, color style.Color) ui.Element {
	// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	b := m.phoneButtonBase().Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Background(style.Transparent), style.Justify(style.Center)).Label(label).Transition(widgets.HoverColors)
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): IsDisabled is gone: a drawing reads p.Disabled(), true while the element or one it is inside is disabled
	if b.Pressed() && !b.IsDisabled() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(m.Pal.line)
	}
	b.Children(func() { widgets.Icon(glyph, size, color) })
	return b
}

// hairline draws a crisp 1-physical-pixel iOS hairline spanning the full width.
// Using 1/scale in a 1pt layout slot prevents fractional-Y collapse on 1x
// renderers while rendering true sub-point hairlines on 2x/3x Retina displays.
func (m *App) hairline() {
	color := m.Pal.sep
	ui.Box().Style(style.Width(style.Fill), style.Height(1)).Draw(func(pt *ui.Painter, r ui.Rect) {
		h := float32(1)
		if s := pt.Scale(); s > 1 {
			h = 1 / s
		}
		pt.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, color, 0)
	})
}

// insetSeparator draws an iOS UITableView-style 1-physical-pixel hairline
// inset 16pt from the leading edge and flush with the trailing edge.
func (m *App) insetSeparator() {
	ui.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 16)).Children(func() {
		color := m.Pal.sep
		ui.Box().Style(style.Grow(1), style.Height(1)).Draw(func(pt *ui.Painter, r ui.Rect) {
			h := float32(1)
			if s := pt.Scale(); s > 1 {
				h = 1 / s
			}
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, color, 0)
		})
	})
}

// groupedSurface returns the card surface for Inset Grouped lists (white in
// light mode, elevated dark gray in dark mode).
func (m *App) groupedSurface() style.Color {
	return m.settingsSurface()
}

// groupedFieldBackground returns the subtle fill for text inputs placed inside
// an Inset Grouped card or directly on a page.
func (m *App) groupedFieldBackground(insideCard bool) style.Color {
	if insideCard {
		if m.Dark {
			return style.Hex("#2c2c2e")
		}
		return style.Hex("#f2f2f7")
	}
	return m.groupedSurface()
}

// mobileInput creates a consistently styled iOS text field.
func (m *App) mobileInput(key string, value *string, label, placeholder string, insideCard bool) ui.Element {
	bg := m.groupedFieldBackground(insideCard)
	// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(m.Pal.line) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
	return ui.TextInput(value).
		Placeholder(placeholder).Key(key).
		Label(label).
		Style(style.Width(style.Fill), style.MinHeight(44), style.Padding(10, 14), style.FontSize(m.Font(16)), style.Background(bg), style.BorderWidth(0.5), style.BorderColor(m.Pal.line), style.Radius(mobileRadiusControl))
}

// mobileTextArea creates a consistently styled iOS multiline text area.
func (m *App) mobileTextArea(key string, value *string, label, placeholder string, minLines, maxLines int, insideCard bool) ui.Element {
	bg := m.groupedFieldBackground(insideCard)
	// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(m.Pal.line) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
	return ui.TextAreaBase(value).
		Placeholder(placeholder).
		Lines(minLines, maxLines).Key(key).
		Label(label).
		Style(style.Width(style.Fill), style.MinHeight(88), style.Padding(12, 14), style.FontSize(m.Font(16)), style.Background(bg), style.BorderWidth(0.5), style.BorderColor(m.Pal.line), style.Radius(mobileRadiusControl))
}

// settingsSwitchRow draws a standard iOS Inset Grouped toggle row: title on the
// leading side, 51×31 UISwitch inside a 44pt touch target on the trailing side.
func (m *App) settingsSwitchRow(key, title string, on *bool, accessibleLabel string, disabled bool) bool {
	changed := false
	ui.Row().Key(key).Style(style.Width(style.Fill), style.MinHeight(52), style.Padding(4, 16), style.Gap(16), style.Align(style.Center)).Children(func() {
		labelColor := m.Pal.ink
		if disabled {
			labelColor = m.Pal.muted
		}
		// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(labelColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(style.FontSize(m.Font(17)), style.TextColor(labelColor), style.Grow(1), style.MinWidth(0))
		// TODO(mygo 1.0): PhoneSwitch no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if m.PhoneSwitch(on, accessibleLabel).Disabled(disabled).Changed() {
			changed = true
		}
	})
	return changed
}

// mobileSegmented draws an iOS UISegmentedControl: rounded translucent track
// with an elevated selected pill, subtle shadow, and selection haptics.
func (m *App) mobileSegmented(key, groupLabel string, selected int, disabled bool, items ...string) (int, bool) {
	if len(items) == 0 {
		return selected, false
	}
	trackBg := style.RGBA(118, 118, 128, 0.12)
	thumbBg := style.Hex("#ffffff")
	if m.Dark {
		trackBg = style.RGBA(118, 118, 128, 0.24)
		thumbBg = style.Hex("#636366")
	}
	next, changed := selected, false
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Padding(3), style.Gap(2), style.Radius(10), style.Background(trackBg), style.Align(style.Stretch)).Role(ui.RoleRadioGroup).Label(groupLabel).Children(func() {
		for i, label := range items {
			active := i == selected
			b := ui.ButtonBase().Key(i).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(38), style.Padding(6, 8), style.Radius(8), style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.Center)).
				Role(ui.RoleRadio).Checked(active).Label(label).Disabled(disabled)
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			if active {
				// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(thumbBg).Shadow(0, 1, 3, 0, style.RGBA(0, 0, 0, 0.14))
			} else if b.Pressed() && !disabled {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(trackBg)
			}
			weight := 500
			if active {
				weight = 600
			}
			b.Children(func() {
				// TODO(mygo 1.0): .FontSize(min(m.Font(14), 18)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(m.Pal.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(style.FontSize(min(m.Font(14), 18)), style.FontWeight(style.Weight(weight)), style.TextColor(m.Pal.ink), style.SingleLine(true), style.Ellipsis("…"))
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if b.Clicked() && !active {
				mobileFeedback(mygo.Haptics.Selection)
				next, changed = i, true
			}
		}
	})
	return next, changed
}

// primaryActionButton renders a full-width iOS prominent button (systemBlue
// fill, crisp white text, 14pt continuous-feel corners).
func (m *App) primaryActionButton(key, label string, disabled bool) ui.Element {
	bg, fg := m.Pal.link, style.RGB(255, 255, 255)
	if disabled {
		bg, fg = m.Pal.line, m.Pal.muted
	}
	// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := m.phoneButton().Style(style.Width(style.Fill), style.MinHeight(50), style.Padding(12, 18), style.Radius(mobileRadiusCard), style.Background(bg), style.Justify(style.Center)).Label(label).Disabled(disabled)
	b.Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(m.Font(16)), style.FontWeight(600), style.TextColor(fg))
	})
	return b
}

// secondaryActionButton renders a full-width iOS tinted (.bordered) secondary
// button that reads cleanly on both plain and inset-grouped backgrounds.
func (m *App) secondaryActionButton(key, label string, disabled bool) ui.Element {
	bg, fg := m.Pal.link.Alpha(0.11), m.Pal.link
	if m.Dark {
		bg = m.Pal.link.Alpha(0.20)
	}
	if disabled {
		bg, fg = m.Pal.line, m.Pal.muted
	}
	// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := m.phoneButton().Style(style.Width(style.Fill), style.MinHeight(48), style.Padding(11, 18), style.Radius(mobileRadiusCard), style.Background(bg), style.Justify(style.Center)).Label(label).Disabled(disabled)
	b.Children(func() {
		// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(m.Font(15)), style.FontWeight(600), style.TextColor(fg))
	})
	return b
}

// bottomBarDivider wraps a fixed bottom action container with a clean 0.5pt
// top hairline separator and safe background.
func (m *App) bottomActionBar(bg style.Color, content func()) {
	ui.Column().Key("bottom-bar").Style(style.Width(style.Fill), style.Background(bg)).Children(func() {
		// TODO(mygo 1.0): hairline no longer takes a context: give the key to the element it makes with .Key
		m.hairline()
		ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(8)).Children(content)
	})
}

// mobileBottomSheet shares the safe-area anchoring and motion of phone sheets.
func (m *App) mobileBottomSheet(key string, open *bool, title string, content func(ui.Element)) {
	c := ui.Current()
	target := float32(0)
	if *open {
		target = 1
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	shown := c.Root().AnimateTo(key, target, widgets.SpringSheet)
	visible := *open || shown > 0.001
	safe := safeAreaOf()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	_, height := c.Size()
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep visible in a *ui.Signal and pass it
	ui.DialogBase(&visible, func(backdrop, panel ui.Element) {
		backdrop.Background(style.RGBA(0, 0, 0, 0.35*max(0, min(shown, 1)))).AlignItems(style.Center).Justify(style.End).
			Padding(safe.Top+12, safe.Right+12, safe.Bottom+8, safe.Left+12)
		// The previous height carries the whole sheet past the bottom on exit.
		hidden := height
		if h := panel.Bounds().H; h > 0 {
			hidden = h + safe.Bottom + 8
		}
		panel.Column().FillWidth().MaxWidth(520).MaxHeight(max(0, height-safe.Top-safe.Bottom-20)).MinHeight(0).
			Translate(0, hidden*(1-shown)).Disabled(!*open).Label(title)
		content(panel)
	}).Key(key)

	if !visible {
		*open = false
	}
}

// mobileAlertConfirm shows an iOS-style centered confirmation dialog for
// destructive actions (such as removing a paired desktop).
func (m *App) mobileAlertConfirm(key string, open *bool, title, message, confirmLabel string, destructive bool, onConfirm func()) {
	if !*open {
		return
	}
	p := m.Pal
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		widgets.DialogMotion(backdrop, panel)
		backdrop.Background(style.RGBA(0, 0, 0, 0.4)).AlignItems(style.Center).Justify(style.Center).Padding(24)
		panel.Column().Width(270).MaxWidth(320).Radius(14).Clip().Background(m.groupedSurface()).
			Shadow(0, 12, 32, 0, style.RGBA(0, 0, 0, 0.25)).Label(title)
		ui.Column().Style(style.Width(style.Fill), style.Padding(20, 16, 16, 16), style.Gap(6), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(title).Style(style.FontSize(m.Font(17)), style.FontWeight(600), style.TextAlign(style.Center))
			if message != "" {
				// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(message).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.TextAlign(style.Center), style.LineHeight(1.35))
			}
		})
		// TODO(mygo 1.0): hairline no longer takes a context: give the key to the element it makes with .Key
		m.hairline()
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Stretch)).Children(func() {
			// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
			// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
			cancel := m.phoneButtonBase().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(44), style.Padding(10, 8), style.Radius(0), style.Justify(style.Center)).Label(tr("Cancel")).Transition(widgets.HoverColors)
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			if cancel.Pressed() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				cancel.Background(p.line)
			}
			cancel.Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(p.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Cancel")).Style(style.FontSize(m.Font(17)), style.TextColor(p.link), style.SingleLine(true), style.Ellipsis("…"))
			})
			// TODO(mygo 1.0): this handler changes *open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			cancel.OnClick(func() {
				*open = false
			})
			// TODO(mygo 1.0): .Background(p.sep) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(0.5), style.Height(style.Fill), style.Background(p.sep))
			confirmColor := p.link
			if destructive {
				confirmColor = p.danger
			}
			// TODO(mygo 1.0): phoneButtonBase no longer takes a context: give the key to the element it makes with .Key
			confirm := m.phoneButtonBase().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(44), style.Padding(10, 8), style.Radius(0), style.Justify(style.Center)).Label(confirmLabel).Transition(widgets.HoverColors)
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			if confirm.Pressed() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				confirm.Background(p.line)
			}
			confirm.Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(confirmColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(confirmLabel).Style(style.FontSize(m.Font(17)), style.FontWeight(600), style.TextColor(confirmColor), style.SingleLine(true), style.Ellipsis("…"))
			})
			confirm.OnClick(func() {
				*open = false
				onConfirm()
			})
		})
	}).Key(key)

}
