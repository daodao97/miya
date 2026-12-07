package widgets

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Settings follow macOS System Settings: a titled, rounded group of rows
// split by hairlines inset from the leading edge, an optional footnote under
// the group, regular-weight row titles and secondary text below them.
const (
	settingsRadius = 10
	settingsInset  = 14
)

// SettingsGroup is a titled group of settings rows with an optional note
// under it. Each row gets the group's padding.
func SettingsGroup(title, footnote string, rows ...func()) {
	settingsGroup(title, footnote, nil, true, rows)
}

// SettingsGroupActions is a SettingsGroup with actions beside its title.
func SettingsGroupActions(title, footnote string, actions func(), rows ...func()) {
	settingsGroup(title, footnote, actions, true, rows)
}

// SettingsList is a group whose rows draw their own padding, for rows that
// are buttons filling the row, such as a list of choices.
func SettingsList(title, footnote string, rows ...func()) {
	settingsGroup(title, footnote, nil, false, rows)
}

func settingsGroup(title, footnote string, actions func(), padded bool, rows []func()) {
	ui.Column().Key("group:"+title).Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8)).Children(func() {
		if title != "" || actions != nil {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(22), s.Align(s.Center), s.Gap(8), s.Padding(0, 2, 0, 2)).Children(func() {
				ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(Ink), s.Grow(1), s.MinWidth(0))
				if actions != nil {
					ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(6)).Children(actions)
				}
			})
		}
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Background(Panel), s.BorderWidth(1), s.BorderColor(Line), s.Radius(settingsRadius), s.Overflow(s.Clip)).Children(func() {
			for i, row := range rows {
				if i > 0 {
					SettingsSeparator()
				}
				box := ui.Column().Key(fmt.Sprint("row", i)).Style(s.Width(s.Fill), s.MinWidth(0))
				if padded {
					box.Style(s.MinHeight(44), s.Justify(s.Center), s.Padding(11, settingsInset), s.Gap(10))
				}
				box.Children(row)
			}
		})
		if footnote != "" {
			ui.Text(footnote).Style(s.FontSize(11), s.TextColor(Muted), s.LineHeight(1.5), s.Padding(0, 2, 0, 2))
		}
	})
}

// SettingsSeparator is the hairline between rows, inset from the leading
// edge as in macOS lists.
func SettingsSeparator() {
	ui.Box().Style(s.Width(s.Fill), s.Padding(0, 0, 0, settingsInset)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(Line))
	})
}

// SettingLabel is a setting's name with its explanation below.
func SettingLabel(title, help string) ui.Element {
	return ui.Column().Style(s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.TextColor(Ink))
		if help != "" {
			ui.Text(help).Style(s.FontSize(11), s.TextColor(Muted), s.LineHeight(1.45))
		}
	})
}

// SettingRow puts a setting's label on the leading side and its control on
// the trailing side.
func SettingRow(title, help string, control func()) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(16)).Children(func() {
		SettingLabel(title, help).Style(s.Grow(1))
		if control != nil {
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(control)
		}
	})
}

// SettingsHeader titles a section of a settings page, with an explanation
// and actions on the trailing side.
func SettingsHeader(title, subtitle string, actions func()) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Start), s.Gap(12), s.Padding(0, 2, 0, 2)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(600), s.TextColor(Ink))
			if subtitle != "" {
				ui.Text(subtitle).Style(s.FontSize(12), s.TextColor(Muted), s.LineHeight(1.5))
			}
		})
		if actions != nil {
			ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(8)).Children(actions)
		}
	})
}

// SettingsCard is the plain rounded panel free-form settings content sits in.
func SettingsCard() ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Padding(14, settingsInset), s.Gap(12), s.Background(Panel), s.BorderWidth(1), s.BorderColor(Line), s.Radius(settingsRadius))
}

// SmallButton is the compact outlined button for secondary actions, like a
// macOS push button at the small control size.
func SmallButton(label string, disabled any) ui.Element {
	b := Quiet().Style(
		s.Height(26),
		s.Padding(0, 10, 0, 10),
		s.Radius(6),
		s.BorderWidth(1),
		s.BorderColor(Border),
		s.Background(Panel),
		s.Hover(s.Background(Hover)),
		s.Disabled(s.Background(Panel), s.TextColor(Faint)),
		HoverColors,
	).Label(label)
	switch d := disabled.(type) {
	case bool:
		b.Disabled(d)
	case func() bool:
		b.Disabled(d)
	case ui.Reader[bool]:
		b.Disabled(d.Get)
	default:
		panic("widgets.SmallButton: disabled must be bool, func() bool, or ui.Reader[bool]")
	}
	return b.Children(func() { ui.Text(label).Style(s.FontSize(12)) })
}

// Option pairs a typed value with its localized display label for SelectOption
// and SegmentedOption.
type Option[T comparable] struct {
	Value T
	Label string
}

// SelectOption renders a ui.Select over typed options, calling onChange when
// the user picks a different option.
func SelectOption[T comparable](key string, current T, options []Option[T], configure func(ui.Element), onChange func(T)) {
	if len(options) == 0 {
		return
	}
	labels := make([]string, len(options))
	selected := options[0].Label
	for i, opt := range options {
		labels[i] = opt.Label
		if opt.Value == current {
			selected = opt.Label
		}
	}
	sig := ui.NewSignal(selected)
	el := ui.Select(sig, labels)
	if key != "" {
		el.Key(key)
	}
	if configure != nil {
		configure(el)
	}
	el.OnChange(func() {
		chosen := sig.Peek()
		for _, opt := range options {
			if opt.Label == chosen && opt.Value != current {
				if onChange != nil {
					onChange(opt.Value)
				}
				return
			}
		}
	})
}

// SegmentedOption renders a ui.Segmented control over typed options, calling
// onChange when the user picks a different option.
func SegmentedOption[T comparable](key string, current T, options []Option[T], configure func(ui.Element), onChange func(T)) {
	if len(options) == 0 {
		return
	}
	labels := make([]string, len(options))
	idx := 0
	for i, opt := range options {
		labels[i] = opt.Label
		if opt.Value == current {
			idx = i
		}
	}
	sig := ui.NewSignal(idx)
	el := ui.Segmented(sig, labels...)
	if key != "" {
		el.Key(key)
	}
	if configure != nil {
		configure(el.Element)
	}
	el.OnChange(func() {
		next := sig.Peek()
		if next >= 0 && next < len(options) && options[next].Value != current {
			if onChange != nil {
				onChange(options[next].Value)
			}
		}
	})
}

// SettingSwitch renders a SettingRow whose trailing control is a ui.Switch,
// calling onChange when toggled.
func SettingSwitch(key, title, help string, on, disabled bool, onChange func(bool)) {
	sig := ui.NewSignal(on)
	SettingRow(title, help, func() {
		ui.Switch(sig, "").Key(key).Label(title).Disabled(disabled).OnChange(func() {
			if !disabled && onChange != nil {
				onChange(sig.Peek())
			}
		})
	})
}
