package widgets

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"miya/internal/bot"
)

type GroupDraft struct {
	Mode    string
	Members []string
}

func (g GroupDraft) SubmitLabel() string {
	if g.Mode != "" {
		return tr("Create group")
	}
	return tr("Create bot")
}
func (g GroupDraft) MissingMembers() bool { return g.Mode == "custom" && len(g.Members) == 0 }

func (g GroupDraft) Starters(name string) []bot.Starter {
	prefix := strings.TrimSpace(name) + " · "
	switch g.Mode {
	case "dev":
		return []bot.Starter{
			{Name: prefix + tr("Engineer"), Purpose: tr("Implement changes and verify them with targeted tests."), Avatar: "squircle:green"},
			{Name: prefix + tr("Reviewer"), Purpose: tr("Review changes for regressions, edge cases and missing tests."), Avatar: "shield:violet"},
		}
	case "writing":
		return []bot.Starter{
			{Name: prefix + tr("Writer"), Purpose: tr("Draft clear content for the intended audience."), Avatar: "cloud:magenta"},
			{Name: prefix + tr("Editor"), Purpose: tr("Check facts, structure and tone before publication."), Avatar: "gem:orange"},
		}
	}
	return nil
}

func (g *GroupDraft) Draw(views []bot.View, name *string, busy bool, font float32, refresh func()) {
	ui.Column().Style(s.Width(s.Fill), s.Background(Panel), s.Radius(12), s.Padding(4, 10)).Children(func() {
		for _, opt := range []struct{ mode, title string }{{"", tr("Personal assistant")}, {"custom", tr("Group chat")}, {"dev", tr("Development team")}, {"writing", tr("Writing team")}} {
			groupOption("kind:"+opt.mode, opt.title, opt.mode == g.Mode, busy, font, func() {
				if *name == "" || *name == tr("Development team") || *name == tr("Writing team") {
					*name = ""
					if opt.mode == "dev" || opt.mode == "writing" {
						*name = opt.title
					}
				}
				*g = GroupDraft{Mode: opt.mode}
				refresh()
			})
		}
		if g.Mode != "" {
			ui.Text(tr("The group coordinator routes @mentions. Each member replies in a separate session.")).Style(s.FontSize(font-1), s.TextColor(Muted), s.Padding(8))
			if g.Mode == "custom" {
				GroupMembers(views, g.Members, busy, font, func(next []string) { g.Members = next; refresh() })
			} else {
				ui.Text(tr("Also creates two assistants:")).Style(s.FontSize(font-1), s.TextColor(Muted), s.Padding(8))
				for _, role := range g.Starters(*name) {
					ui.Text(role.Name).Style(s.FontSize(font), s.TextColor(Ink), s.Padding(4, 8))
					ui.Text(role.Purpose).Style(s.FontSize(font-1), s.TextColor(Muted), s.Padding(0, 8, 8, 8))
				}
			}
		}
	})
}

func GroupMembers(views []bot.View, ids []string, busy bool, font float32, change func([]string)) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(8)).Children(func() {
		ui.Text(tr("Group members")).Style(s.FontSize(font), s.FontWeight(600), s.TextColor(Ink))
		var active []string
		var available []bot.View
		for _, v := range views {
			if len(v.Members) > 0 {
				continue
			}
			if slices.Contains(ids, v.ID) {
				active = append(active, v.ID)
			}
			available = append(available, v)
		}
		if len(available) == 0 {
			ui.Text(tr("Create an assistant first or choose a team template.")).Style(s.FontSize(font-1), s.TextColor(Muted))
		}
		for _, v := range available {
			selected := slices.Contains(active, v.ID)
			label := v.Name
			if v.Paused {
				label += " · " + tr("Paused")
			}
			groupOption("member:"+v.ID, label, selected, busy || (!selected && v.Paused), font, func() {
				next := slices.Clone(active)
				if selected {
					idx := slices.Index(next, v.ID)
					next = slices.Delete(next, idx, idx+1)
				} else {
					next = append(next, v.ID)
				}
				change(next)
			})
		}
	})
}

func groupOption(key, label string, selected, busy bool, font float32, click func()) {
	Quiet().Key(key).Label(label).Disabled(busy).Style(s.Width(s.Fill), s.Height(52), s.Padding(0, 8), s.Gap(8), HoverColors).Children(func() {
		ui.Text(label).Style(s.Grow(1), s.MinWidth(0), s.FontSize(font), s.TextColor(Ink), s.SingleLine(true), s.Ellipsis("…"))
		if selected {
			Icon("check", 17, Accent)
		}
	}).OnClick(click)
}
