package desktopui

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

func (app *App) modelMenu() {
	const visibleRows, rowHeight = 8, 34
	type option = widgets.Option[string]
	choices := ui.NewMemoFunc(func() []option {
		app.track()
		b := app.C.CurrentAgentControls()
		ids := b.ModelChoices()
		out := make([]option, 0, len(ids))
		for _, id := range ids {
			out = append(out, option{Value: id, Label: b.ModelLabel(id)})
		}
		return out
	}, slices.Equal)
	current := ui.NewMemo(func() string {
		app.track()
		return app.C.CurrentAgentControls().Model()
	})
	searchable := func() bool { return len(choices.Get()) > visibleRows }
	query := ui.NewSignal("")
	results := ui.NewMemoFunc(func() []option {
		all := choices.Get()
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		if len(all) <= visibleRows || q == "" {
			return all
		}
		var matches []option
		for _, item := range all {
			if strings.Contains(strings.ToLower(item.Value), q) || strings.Contains(strings.ToLower(item.Label), q) {
				matches = append(matches, item)
			}
		}
		return matches
	}, slices.Equal)
	pick := func(id string) {
		app.C.CurrentAgentControls().SetModel(id)
		app.modelOpen = false
		app.Bump()
	}

	initial := slices.IndexFunc(choices.Peek(), func(item option) bool { return item.Value == current.Peek() })
	cursor := ui.NewSignal(max(0, initial))
	var list *ui.ListElement[option, string]
	ui.Show(searchable, func() {
		label := tr("Search models")
		input := ui.TextInput(query).Placeholder(label)
		input.Key("model-search").Label(label).Style(s.Width(s.Fill)).AutoFocus()
		input.OnChange(func() {
			cursor.Set(0)
			if list != nil {
				list.ScrollTo(0, s.Start)
			}
		})
		move := func(step int) {
			if n := len(results.Get()); n > 0 {
				i := (cursor.Peek() + step + n) % n
				cursor.Set(i)
				if list != nil {
					list.ScrollTo(i, 0)
				}
			}
		}
		input.OnShortcut(0, ui.KeyDown, func() { move(1) })
		input.OnShortcut(0, ui.KeyUp, func() { move(-1) })
		input.OnSubmit(func() {
			if items := results.Get(); len(items) > 0 {
				pick(items[min(cursor.Peek(), len(items)-1)].Value)
			}
		})
	}, func() {
		ui.Text(tr("Model")).Style(s.FontWeight(600))
	})
	// Keep the search field stationary as the bottom-anchored popover filters.
	height := func() float32 { return float32(min(visibleRows, max(1, len(choices.Get()))) * rowHeight) }
	ui.Show(func() bool { return len(results.Get()) == 0 }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(height), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			widgets.MutedText(tr("No matching models"))
		})
	}, func() {
		list = ui.List(results, func(item option) string { return item.Value }, func(item option, row ui.ListRow) {
			b := widgets.Quiet().Key(item.Value).Label(item.Label).Tooltip(item.Label).
				Style(s.Width(s.Fill), s.Padding(0, 16, 0, 9), s.When(func() bool { return row.Index() == cursor.Get() }, s.Background(widgets.Chosen)))
			b.Children(func() {
				ui.Text(item.Label).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
				ui.Show(func() bool { return current.Get() == item.Value }, func() {
					widgets.Icon("check", 14, widgets.Accent)
				})
			})
			b.OnClick(func() { pick(item.Value) })
		}).RowHeight(rowHeight).Style(s.Width(s.Fill), s.Height(height))
		list.Element.Key("model-results").KeepScrollbars(true)
		list.ScrollTo(cursor.Peek(), s.Center)
		ui.OnCleanup(func() { list = nil })
	})
}
