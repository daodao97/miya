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
	ctx := ui.Current()
	leadingWidth := func() float32 {
		if trailingSlots > 1 && ctx.Size().Get().Width < 375 {
			return 44
		}
		return slotWidth
	}
	ui.Column().Key("nav-bar").Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinHeight(mobileNavHeight), style.Padding(0, 12), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Row().Key("nav-leading").Style(style.MinWidth(leadingWidth), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Start)).Children(func() {
				m.navigationBack(o.Path)
			})
			ui.Column().Key("nav-title").Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip), style.Align(style.Center), style.Gap(2)).Children(func() {
				titleSize := min(m.Font(16), 20)
				ui.Text(o.Title).Style(style.Width(style.Fill), style.FontSize(titleSize), style.FontWeight(600), style.LetterSpacing(-0.01*titleSize), style.TextAlign(style.Center), style.SingleLine(true), style.Ellipsis("…")).ContentTransition(ui.ContentTransition{})
				if o.SubtitleView != nil {
					o.SubtitleView()
				} else if o.Subtitle != "" {
					ui.Text(o.Subtitle).Style(style.Width(style.Fill), style.FontSize(min(m.Font(12), 15)), style.TextColor(p.muted), style.TextAlign(style.Center), style.SingleLine(true), style.Ellipsis("…")).ContentTransition(ui.ContentTransition{})
				}
			})
			ui.Row().Key("nav-trailing").Style(style.MinWidth(slotWidth), style.NoShrink(true), style.Gap(8), style.Align(style.Center), style.Justify(style.End)).Children(func() {
				if o.Trailing != nil {
					o.Trailing()
				}
			})
		})
		if o.Divider {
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
	b := m.phoneCard().Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Background(m.navCircleSurface(path)), style.BorderWidth(0.5), style.BorderColor(m.composerEdge()), style.Justify(style.Center)).Label(label)
	if !m.Dark {
		b.Style(style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: style.RGBA(0, 0, 0, 0.06)}))
	}
	b.Children(func() { widgets.Icon(glyph, size, m.Pal.ink) })
	return b
}

// navActionTinted is a transparent inline 44×44 icon button for rows, search
// fields, and drawer headers where a floating circle would compete with chrome.
func (m *App) navActionTinted(key, label, glyph string, size float32, color style.Color) ui.Element {
	b := m.phoneButtonBase().Style(style.Width(44), style.Height(44), style.Padding(0), style.Radius(22), style.Background(style.Transparent), style.Justify(style.Center)).Label(label).Style(widgets.HoverColors)
	b.Style(style.Pressed(style.Background(m.Pal.line)))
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

func (m *App) verticalHairline() {
	color := m.Pal.sep
	ui.Box().Style(style.Width(1), style.Height(style.Fill)).Draw(func(pt *ui.Painter, r ui.Rect) {
		w := float32(1)
		if s := pt.Scale(); s > 1 {
			w = 1 / s
		}
		pt.Fill(ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y, W: w, H: r.H}, color, 0)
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
func (m *App) mobileInput(key string, value *string, label, placeholder string, insideCard bool) *ui.TextInputElement {
	return m.mobileInputSignal(key, widgets.ValueSignal(value), label, placeholder, insideCard)
}

func (m *App) mobileInputSignal(key string, value *ui.Signal[string], label, placeholder string, insideCard bool) *ui.TextInputElement {
	bg := m.groupedFieldBackground(insideCard)
	input := ui.TextInput(value).Placeholder(placeholder)
	input.Key(key).
		Label(label).
		Style(style.Width(style.Fill), style.MinHeight(44), style.Padding(10, 14), style.FontSize(m.Font(16)), style.Background(bg), style.BorderWidth(0.5), style.BorderColor(m.Pal.line), style.Radius(mobileRadiusControl))
	return input
}

// mobileTextArea creates a consistently styled iOS multiline text area.
func (m *App) mobileTextArea(key string, value *string, label, placeholder string, minLines, maxLines int, insideCard bool) ui.Element {
	return m.mobileTextAreaSignal(key, widgets.ValueSignal(value), label, placeholder, minLines, maxLines, insideCard).Element
}

func (m *App) mobileTextAreaSignal(key string, value *ui.Signal[string], label, placeholder string, minLines, maxLines int, insideCard bool) *ui.TextAreaElement {
	bg := m.groupedFieldBackground(insideCard)
	input := ui.TextAreaBase(value)
	input.
		Placeholder(placeholder).
		Lines(minLines, maxLines).Key(key).
		Label(label).
		Style(style.Width(style.Fill), style.MinHeight(88), style.Padding(12, 14), style.FontSize(m.Font(16)), style.Background(bg), style.BorderWidth(0.5), style.BorderColor(m.Pal.line), style.Radius(mobileRadiusControl))
	return input
}

// settingsSwitchRow draws a standard iOS Inset Grouped toggle row: title on the
// leading side, 51×31 UISwitch inside a 44pt touch target on the trailing side.
func (m *App) settingsSwitchRow(key, title string, on *bool, accessibleLabel string, disabled bool, action ...func()) {
	ui.Row().Key(key).Style(style.Width(style.Fill), style.MinHeight(52), style.Padding(4, 16), style.Gap(16), style.Align(style.Center)).Children(func() {
		labelColor := m.Pal.ink
		if disabled {
			labelColor = m.Pal.muted
		}
		ui.Text(title).Style(style.FontSize(m.Font(17)), style.TextColor(labelColor), style.Grow(1), style.MinWidth(0))
		m.PhoneSwitch(on, accessibleLabel).Disabled(disabled).OnChange(func() {
			for _, fn := range action {
				fn()
			}
			m.Refresh()
		})
	})
}

// mobileSegmented draws an iOS UISegmentedControl: rounded translucent track
// with an elevated selected pill, subtle shadow, and selection haptics.
func (m *App) mobileSegmented(key, groupLabel string, selected int, disabled bool, choose func(int), items ...string) {
	m.mobileSegmentedHeight(key, groupLabel, selected, disabled, 38, choose, items...)
}

func (m *App) mobileSegmentedHeight(key, groupLabel string, selected int, disabled bool, minHeight float32, choose func(int), items ...string) {
	if len(items) == 0 {
		return
	}
	trackBg := style.RGBA(118, 118, 128, 0.12)
	thumbBg := style.Hex("#ffffff")
	if m.Dark {
		trackBg = style.RGBA(118, 118, 128, 0.24)
		thumbBg = style.Hex("#636366")
	}
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Padding(3), style.Gap(2), style.Radius(10), style.Background(trackBg), style.Align(style.Stretch)).Role(ui.RoleRadioGroup).Label(groupLabel).Children(func() {
		for i, label := range items {
			active := i == selected
			b := ui.ButtonBase().Key(i).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(minHeight), style.Padding(6, 8), style.Radius(8), style.Direction(style.Horizontal), style.Align(style.Center), style.Justify(style.Center)).
				Role(ui.RoleRadio).Checked(active).Label(label).Disabled(disabled)
			if active {
				b.Style(style.Background(thumbBg)).Style(style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: style.RGBA(0, 0, 0, 0.14)}))
			} else {
				b.Style(style.Pressed(style.Background(trackBg)))
			}
			weight := 500
			if active {
				weight = 600
			}
			b.Children(func() {
				ui.Text(label).Style(style.FontSize(min(m.Font(14), 18)), style.FontWeight(style.Weight(weight)), style.TextColor(m.Pal.ink), style.SingleLine(true), style.Ellipsis("…"))
			})
			b.OnClick(func() {
				defer m.Refresh()
				if !active {
					mobileFeedback(mygo.Haptics.Selection)
					choose(i)
					m.Refresh()
				}
			})
		}
	})
}

// primaryActionButton renders a full-width iOS prominent button (systemBlue
// fill, crisp white text, 14pt continuous-feel corners).
func (m *App) primaryActionButton(key, label string, disabled bool) ui.Element {
	bg, fg := m.Pal.link, style.RGB(255, 255, 255)
	if disabled {
		bg, fg = m.Pal.line, m.Pal.muted
	}
	b := m.phoneButton().Style(style.Width(style.Fill), style.MinHeight(50), style.Padding(12, 18), style.Radius(mobileRadiusCard), style.Background(bg), style.Justify(style.Center)).Label(label).Disabled(disabled)
	b.Children(func() {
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
	b := m.phoneButton().Style(style.Width(style.Fill), style.MinHeight(48), style.Padding(11, 18), style.Radius(mobileRadiusCard), style.Background(bg), style.Justify(style.Center)).Label(label).Disabled(disabled)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(m.Font(15)), style.FontWeight(600), style.TextColor(fg))
	})
	return b
}

// bottomBarDivider wraps a fixed bottom action container with a clean 0.5pt
// top hairline separator and safe background.
func (m *App) bottomActionBar(bg style.Color, content func()) {
	ui.Column().Key("bottom-bar").Style(style.Width(style.Fill), style.Background(bg)).Children(func() {
		m.hairline()
		ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16), style.Gap(8)).Children(content)
	})
}

// mobileBottomSheet shares the safe-area anchoring and motion of phone sheets.
func (m *App) mobileBottomSheet(key string, open *bool, title string, content func(ui.Element)) {
	ctx := ui.Current()
	insets := ctx.SafeArea()
	visible := ui.NewSignal(*open)
	ui.Watch(func() bool {
		m.revision().Get()
		return *open
	}, func(value, _ bool) { visible.Set(value) })
	ui.Watch(visible.Get, func(value, _ bool) {
		if *open != value {
			*open = value
			m.Refresh()
		}
	})
	ui.DialogBase(visible, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.35)), style.Align(style.Center), style.Justify(style.End),
			style.Dynamic(func() style.Attr {
				safe := insets.Get()
				return style.Padding(safe.Top+12, safe.Right+12, safe.Bottom+8, safe.Left+12)
			}))
		panel.Key(key).Style(style.Direction(style.Vertical), style.Width(style.Fill), style.MaxWidth(520), style.MinHeight(0),
			style.MaxHeight(func() float32 {
				safe := insets.Get()
				return max(0, ctx.Size().Get().Height-safe.Top-safe.Bottom-20)
			}),
			ui.Animate(&ui.Transition{Pose: true, Animation: widgets.SpringSheet, ExitDuration: widgets.FadeOut}),
			style.Enter(style.Y(ctx.Size().Get().Height)), style.Exit(style.Y(ctx.Size().Get().Height))).Label(title)
		content(panel)
	})
}

// mobileRunningDot renders a crisp static accent status dot matching
// widgets.RunningLabel so active rows read clearly without continuous frame
// redraws burning battery or CPU.
func (m *App) mobileRunningDot(size float32, label any) ui.Element {
	inner := float32(6)
	if size <= 12 {
		inner = 5
	}
	dot := ui.Row().Key("running").
		Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(size/2), style.Background(m.Pal.link.Alpha(0.16)), style.Align(style.Center), style.Justify(style.Center))
	switch v := label.(type) {
	case string:
		dot.Label(v)
	case func() string:
		dot.Label(v)
	}
	dot.Children(func() {
		ui.Box().Style(style.Width(inner), style.Height(inner), style.Radius(inner/2), style.Background(m.Pal.link))
	})
	return dot
}

// mobileAlertDialog renders the unified iOS-style centered alert shell shared
// by confirmation and single-field input dialogs.
func (m *App) mobileAlertDialog(key string, isOpen func() bool, onDismiss func(), width float32, label string, content func(close func())) {
	insets := ui.Current().SafeArea()
	visible := ui.NewSignal(isOpen())
	ui.Watch(func() bool {
		m.revision().Get()
		return isOpen()
	}, func(value, _ bool) { visible.Set(value) })
	ui.Watch(visible.Get, func(value, _ bool) {
		if !value && isOpen() && onDismiss != nil {
			onDismiss()
		}
	})
	ui.DialogBase(visible, func(backdrop, panel ui.Element) {
		widgets.DialogMotion(backdrop, panel)
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.4)), style.Align(style.Center), style.Justify(style.Center),
			style.Dynamic(func() style.Attr {
				safe := insets.Get()
				return style.Padding(safe.Top+24, safe.Right+24, safe.Bottom+24, safe.Left+24)
			}))
		panel.Key(key).Style(style.Direction(style.Vertical), style.Width(width), style.MaxWidth(320), style.Radius(mobileRadiusCard), style.Overflow(style.Clip), style.Background(m.groupedSurface()), style.Shadow(style.BoxShadow{Y: 12, Blur: 32, Color: style.RGBA(0, 0, 0, 0.25)})).Label(label)
		content(func() { visible.Set(false) })
	})
}

// mobileAlertConfirm shows an iOS-style centered confirmation dialog for
// destructive actions (such as removing a paired desktop).
func (m *App) mobileAlertConfirm(key string, open *bool, title, message, confirmLabel string, destructive bool, onConfirm func()) {
	p := m.Pal
	m.mobileAlertDialog(key, func() bool { return *open }, func() {
		*open = false
		m.Refresh()
	}, 270, title, func(close func()) {
		ui.Column().Style(style.Width(style.Fill), style.Padding(20, 16, 16, 16), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(title).Style(widgets.SectionTitle(m.Font(17)), style.TextAlign(style.Center))
			if message != "" {
				ui.Text(message).Style(style.FontSize(m.Font(13)), style.TextColor(p.muted), style.TextAlign(style.Center), widgets.ProseBody(1.45))
			}
		})
		m.hairline()
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Stretch)).Children(func() {
			cancel := m.phoneButtonBase().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(44), style.Padding(10, 8), style.Radius(0), style.Justify(style.Center)).Label(tr("Cancel")).Style(widgets.HoverColors)
			cancel.Style(style.Pressed(style.Background(p.line)))
			cancel.Children(func() {
				ui.Text(tr("Cancel")).Style(style.FontSize(m.Font(17)), style.TextColor(p.link), style.SingleLine(true), style.Ellipsis("…"))
			})
			cancel.OnClick(func() {
				defer m.Refresh()
				close()
			})
			m.verticalHairline()
			confirmColor := p.link
			if destructive {
				confirmColor = p.danger
			}
			confirm := m.phoneButtonBase().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(44), style.Padding(10, 8), style.Radius(0), style.Justify(style.Center)).Label(confirmLabel).Style(widgets.HoverColors)
			confirm.Style(style.Pressed(style.Background(p.line)))
			confirm.Children(func() {
				ui.Text(confirmLabel).Style(style.FontSize(m.Font(17)), style.FontWeight(600), style.TextColor(confirmColor), style.SingleLine(true), style.Ellipsis("…"))
			})
			confirm.OnClick(func() {
				defer m.Refresh()
				close()
				onConfirm()
			})
		})
	})
}
