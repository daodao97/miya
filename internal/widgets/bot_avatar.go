package widgets

import (
	"strings"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/bot"
)

// Template names share a team prefix; use the role's initial instead.
func BotAvatar(name string, group bool, size float32) {
	BotAvatarTone(name, group, size, Chosen, Ink)
}

func BotAvatarTone(name string, group bool, size float32, bg, fg s.Color) {
	label := strings.TrimSpace(name)
	if i := strings.LastIndex(label, " · "); i >= 0 {
		label = strings.TrimSpace(label[i+len(" · "):])
	}
	initial, _ := utf8.DecodeRuneInString(label)
	ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size/2), s.Align(s.Center), s.Justify(s.Center), s.Background(bg)).Children(func() {
		if group {
			Icon("message-circle", size*.54, fg)
			return
		}
		if !unicode.IsLetter(initial) && !unicode.IsNumber(initial) {
			Icon("user-circle", size*.60, fg)
			return
		}
		ui.Text(string(unicode.ToUpper(initial))).Style(s.FontSize(size*.44), s.FontWeight(600), s.TextColor(fg))
	})
}

func BotWelcome(b bot.View, views []bot.View, font float32) {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(16, 24)).Children(func() {
		BotAvatar(b.Name, len(b.Members) > 0, 58)
		ui.Text(b.Name).Style(s.FontSize(font+5), s.FontWeight(600), s.TextColor(Ink), s.MaxLines(2), s.Ellipsis("…"))
		detail := b.Purpose
		if len(b.Members) > 0 {
			var names []string
			for _, member := range bot.EligibleRoles(views, b.HomePath) {
				names = append(names, "@"+member.Name)
			}
			detail = strings.Join(names, "   ")
			if detail == "" {
				detail = tr("No active group members")
			}
		}
		if b.Paused {
			detail = tr("Paused")
		}
		if detail != "" {
			ui.Text(detail).Style(s.FontSize(font), s.TextColor(Muted), s.MaxWidth(480), s.MaxLines(3), s.Ellipsis("…"))
		}
	})
}
