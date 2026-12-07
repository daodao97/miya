package mobile

import (
	"github.com/egoist/mygo"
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

func (m *App) navBar(c *ui.Context, o navBarOptions) {
	p := m.Pal
	prevPath := m.activeNavPath
	m.activeNavPath = o.Path
	defer func() { m.activeNavPath = prevPath }()
	trailingSlots := max(1, o.TrailingCount)
	slotWidth := float32(trailingSlots)*44 + float32(max(0, trailingSlots-1))*8
	ui.Column(c.Key("nav-bar")).FillWidth().Shrink(0).Children(func() {
		ui.Row(c).FillWidth().MinHeight(mobileNavHeight).Padding(0, 12).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("nav-leading")).MinWidth(slotWidth).AlignItems(ui.Center).Justify(ui.Start).Children(func() {
				m.navigationBack(c, o.Path)
			})
			ui.Column(c.Key("nav-title")).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
				title := ui.Text(c, o.Title).FontSize(min(m.Font(16), 22)).FontWeight(600).TextAlign(ui.Center).Ellipsis("…").ContentTransition(ui.ContentTransition{})
				if o.Subtitle != "" || o.SubtitleView != nil {
					title.SingleLine()
				} else {
					title.MaxLines(2)
				}
				if o.SubtitleView != nil {
					o.SubtitleView()
				} else if o.Subtitle != "" {
					ui.Text(c, o.Subtitle).FontSize(min(m.Font(12), 15)).TextColor(p.muted).TextAlign(ui.Center).SingleLine().Ellipsis("…").ContentTransition(ui.ContentTransition{})
				}
			})
			ui.Row(c.Key("nav-trailing")).MinWidth(slotWidth).Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				if o.Trailing != nil {
					o.Trailing()
				}
			})
		})
		if o.Divider {
			m.hairline(c.Key("nav-divider"))
		}
	})
}

func (m *App) navCircleSurface(path string) ui.Color {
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
func (m *App) navAction(c *ui.Context, key, label, glyph string) ui.Element {
	return m.navCircle(c, key, label, glyph, 20, m.activeNavPath)
}

func (m *App) navCircle(c *ui.Context, key, label, glyph string, size float32, path string) ui.Element {
	b := m.phoneCard(c.Key(key)).Size(44, 44).Padding(0).Radius(22).
		Background(m.navCircleSurface(path)).Border(0.5, m.composerEdge()).
		Justify(ui.Center).Label(label)
	if !m.Dark {
		b.Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.06))
	}
	b.Children(func() { widgets.Icon(c, glyph, size, m.Pal.ink) })
	return b
}

// navActionTinted is a transparent inline 44×44 icon button for rows, search
// fields, and drawer headers where a floating circle would compete with chrome.
func (m *App) navActionTinted(c *ui.Context, key, label, glyph string, size float32, color ui.Color) ui.Element {
	b := m.phoneButtonBase(c.Key(key)).Size(44, 44).Padding(0).Radius(22).Background(ui.Transparent).Justify(ui.Center).Label(label).Transition(widgets.HoverColors)
	if b.Pressed() && !b.IsDisabled() {
		b.Background(m.Pal.line)
	}
	b.Children(func() { widgets.Icon(c, glyph, size, color) })
	return b
}

// hairline draws a crisp 1-physical-pixel iOS hairline spanning the full width.
// Using 1/scale in a 1pt layout slot prevents fractional-Y collapse on 1x
// renderers while rendering true sub-point hairlines on 2x/3x Retina displays.
func (m *App) hairline(c *ui.Context) {
	color := m.Pal.sep
	ui.Box(c).FillWidth().Height(1).Draw(func(pt *ui.Painter, r ui.Rect) {
		h := float32(1)
		if s := pt.Scale(); s > 1 {
			h = 1 / s
		}
		pt.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, color, 0)
	})
}

// insetSeparator draws an iOS UITableView-style 1-physical-pixel hairline
// inset 16pt from the leading edge and flush with the trailing edge.
func (m *App) insetSeparator(c *ui.Context) {
	ui.Row(c).FillWidth().Padding(0, 0, 0, 16).Children(func() {
		color := m.Pal.sep
		ui.Box(c).Grow(1).Height(1).Draw(func(pt *ui.Painter, r ui.Rect) {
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
func (m *App) groupedSurface() ui.Color {
	return m.settingsSurface()
}

// groupedFieldBackground returns the subtle fill for text inputs placed inside
// an Inset Grouped card or directly on a page.
func (m *App) groupedFieldBackground(insideCard bool) ui.Color {
	if insideCard {
		if m.Dark {
			return ui.Hex("#2c2c2e")
		}
		return ui.Hex("#f2f2f7")
	}
	return m.groupedSurface()
}

// mobileInput creates a consistently styled iOS text field.
func (m *App) mobileInput(c *ui.Context, key string, value *string, label, placeholder string, insideCard bool) ui.Element {
	bg := m.groupedFieldBackground(insideCard)
	return ui.TextInput(c.Key(key), value).
		Label(label).
		Placeholder(placeholder).
		FillWidth().
		MinHeight(44).
		Padding(10, 14).
		FontSize(m.Font(16)).
		Background(bg).
		Border(0.5, m.Pal.line).
		Radius(mobileRadiusControl)
}

// mobileTextArea creates a consistently styled iOS multiline text area.
func (m *App) mobileTextArea(c *ui.Context, key string, value *string, label, placeholder string, minLines, maxLines int, insideCard bool) ui.Element {
	bg := m.groupedFieldBackground(insideCard)
	return ui.TextAreaBase(c.Key(key), value).
		Label(label).
		Placeholder(placeholder).
		Lines(minLines, maxLines).
		FillWidth().
		MinHeight(88).
		Padding(12, 14).
		FontSize(m.Font(16)).
		Background(bg).
		Border(0.5, m.Pal.line).
		Radius(mobileRadiusControl)
}

// settingsSwitchRow draws a standard iOS Inset Grouped toggle row: title on the
// leading side, 51×31 UISwitch inside a 44pt touch target on the trailing side.
func (m *App) settingsSwitchRow(c *ui.Context, key, title string, on *bool, accessibleLabel string, disabled bool) bool {
	changed := false
	ui.Row(c.Key(key)).FillWidth().MinHeight(52).Padding(4, 16).Gap(16).AlignItems(ui.Center).Children(func() {
		labelColor := m.Pal.ink
		if disabled {
			labelColor = m.Pal.muted
		}
		ui.Text(c, title).FontSize(m.Font(17)).TextColor(labelColor).Grow(1).MinWidth(0).Wrap()
		if m.PhoneSwitch(c.Key("toggle"), on, accessibleLabel).Disabled(disabled).Changed() {
			changed = true
		}
	})
	return changed
}

// mobileSegmented draws an iOS UISegmentedControl: rounded translucent track
// with an elevated selected pill, subtle shadow, and selection haptics.
func (m *App) mobileSegmented(c *ui.Context, key, groupLabel string, selected int, disabled bool, items ...string) (int, bool) {
	if len(items) == 0 {
		return selected, false
	}
	trackBg := ui.RGBA(118, 118, 128, 0.12)
	thumbBg := ui.Hex("#ffffff")
	if m.Dark {
		trackBg = ui.RGBA(118, 118, 128, 0.24)
		thumbBg = ui.Hex("#636366")
	}
	next, changed := selected, false
	ui.Row(c.Key(key)).FillWidth().Padding(3).Gap(2).Radius(10).Background(trackBg).
		Role(ui.RoleRadioGroup).Label(groupLabel).AlignItems(ui.Stretch).Children(func() {
		for i, label := range items {
			active := i == selected
			b := ui.ButtonBase(c.Key(i)).Grow(1).Basis(0).MinWidth(0).MinHeight(38).Padding(6, 8).Radius(8).
				Row().AlignItems(ui.Center).Justify(ui.Center).
				Role(ui.RoleRadio).Checked(active).Label(label).Disabled(disabled)
			if active {
				b.Background(thumbBg).Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.14))
			} else if b.Pressed() && !disabled {
				b.Background(trackBg)
			}
			weight := 500
			if active {
				weight = 600
			}
			b.Children(func() {
				ui.Text(c, label).FontSize(min(m.Font(14), 18)).FontWeight(weight).TextColor(m.Pal.ink).SingleLine().Ellipsis("…")
			})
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
func (m *App) primaryActionButton(c *ui.Context, key, label string, disabled bool) ui.Element {
	bg, fg := m.Pal.link, ui.RGB(255, 255, 255)
	if disabled {
		bg, fg = m.Pal.line, m.Pal.muted
	}
	b := m.phoneButton(c.Key(key)).FillWidth().MinHeight(50).Padding(12, 18).Radius(mobileRadiusCard).
		Background(bg).Justify(ui.Center).Label(label).Disabled(disabled)
	b.Children(func() {
		ui.Text(c, label).FontSize(m.Font(16)).FontWeight(600).TextColor(fg)
	})
	return b
}

// secondaryActionButton renders a full-width iOS tinted (.bordered) secondary
// button that reads cleanly on both plain and inset-grouped backgrounds.
func (m *App) secondaryActionButton(c *ui.Context, key, label string, disabled bool) ui.Element {
	bg, fg := m.Pal.link.Alpha(0.11), m.Pal.link
	if m.Dark {
		bg = m.Pal.link.Alpha(0.20)
	}
	if disabled {
		bg, fg = m.Pal.line, m.Pal.muted
	}
	b := m.phoneButton(c.Key(key)).FillWidth().MinHeight(48).Padding(11, 18).Radius(mobileRadiusCard).
		Background(bg).Justify(ui.Center).Label(label).Disabled(disabled)
	b.Children(func() {
		ui.Text(c, label).FontSize(m.Font(15)).FontWeight(600).TextColor(fg)
	})
	return b
}

// bottomBarDivider wraps a fixed bottom action container with a clean 0.5pt
// top hairline separator and safe background.
func (m *App) bottomActionBar(c *ui.Context, bg ui.Color, content func()) {
	ui.Column(c.Key("bottom-bar")).FillWidth().Background(bg).Children(func() {
		m.hairline(c.Key("bar-divider"))
		ui.Column(c).FillWidth().Padding(12, 16).Gap(8).Children(content)
	})
}

// mobileBottomSheet shares the safe-area anchoring and motion of phone sheets.
func (m *App) mobileBottomSheet(c *ui.Context, key string, open *bool, title string, content func(ui.Element)) {
	target := float32(0)
	if *open {
		target = 1
	}
	shown := c.Root().AnimateTo(key, target, widgets.SpringSheet)
	visible := *open || shown > 0.001
	safe := safeAreaOf(c)
	_, height := c.Size()
	ui.DialogBase(c.Key(key), &visible, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.35*max(0, min(shown, 1)))).AlignItems(ui.Center).Justify(ui.End).
			Padding(safe.Top+12, safe.Right+12, safe.Bottom+8, safe.Left+12)
		// The previous height carries the whole sheet past the bottom on exit.
		hidden := height
		if h := panel.Bounds().H; h > 0 {
			hidden = h + safe.Bottom + 8
		}
		panel.Column().FillWidth().MaxWidth(520).MaxHeight(max(0, height-safe.Top-safe.Bottom-20)).MinHeight(0).
			Translate(0, hidden*(1-shown)).Disabled(!*open).Label(title)
		content(panel)
	})
	if !visible {
		*open = false
	}
}

// mobileAlertConfirm shows an iOS-style centered confirmation dialog for
// destructive actions (such as removing a paired desktop).
func (m *App) mobileAlertConfirm(c *ui.Context, key string, open *bool, title, message, confirmLabel string, destructive bool, onConfirm func()) {
	if !*open {
		return
	}
	p := m.Pal
	ui.DialogBase(c.Key(key), open, func(backdrop, panel ui.Element) {
		widgets.DialogMotion(c, backdrop, panel)
		backdrop.Background(ui.RGBA(0, 0, 0, 0.4)).AlignItems(ui.Center).Justify(ui.Center).Padding(24)
		panel.Column().Width(270).MaxWidth(320).Radius(14).Clip().Background(m.groupedSurface()).
			Shadow(0, 12, 32, 0, ui.RGBA(0, 0, 0, 0.25)).Label(title)
		ui.Column(c).FillWidth().Padding(20, 16, 16, 16).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(m.Font(17)).FontWeight(600).TextAlign(ui.Center).Wrap()
			if message != "" {
				ui.Text(c, message).FontSize(m.Font(13)).TextColor(p.muted).TextAlign(ui.Center).LineHeight(1.35).Wrap()
			}
		})
		m.hairline(c.Key("alert-sep"))
		ui.Row(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
			cancel := m.phoneButtonBase(c.Key("cancel")).Grow(1).Basis(0).MinWidth(0).MinHeight(44).Padding(10, 8).Radius(0).Justify(ui.Center).Label(tr("Cancel")).Transition(widgets.HoverColors)
			if cancel.Pressed() {
				cancel.Background(p.line)
			}
			cancel.Children(func() {
				ui.Text(c, tr("Cancel")).FontSize(m.Font(17)).TextColor(p.link).SingleLine().Ellipsis("…")
			})
			if cancel.Clicked() {
				*open = false
			}
			ui.Box(c).Width(0.5).FillHeight().Background(p.sep)
			confirmColor := p.link
			if destructive {
				confirmColor = p.danger
			}
			confirm := m.phoneButtonBase(c.Key("confirm")).Grow(1).Basis(0).MinWidth(0).MinHeight(44).Padding(10, 8).Radius(0).Justify(ui.Center).Label(confirmLabel).Transition(widgets.HoverColors)
			if confirm.Pressed() {
				confirm.Background(p.line)
			}
			confirm.Children(func() {
				ui.Text(c, confirmLabel).FontSize(m.Font(17)).FontWeight(600).TextColor(confirmColor).SingleLine().Ellipsis("…")
			})
			if confirm.Clicked() {
				*open = false
				onConfirm()
			}
		})
	})
}
