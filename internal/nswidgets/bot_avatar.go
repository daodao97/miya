package nswidgets

import (
	"hash/fnv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"

	"miya/internal/bot"
	"miya/locales"
)

// BotRoleTemplate is a one-click specialist template for creating a bot.
type BotRoleTemplate struct {
	ID, Name, Purpose, Avatar string
}

// BotRoleTemplates returns concise preset roles for quick bot creation.
func BotRoleTemplates() []BotRoleTemplate {
	return []BotRoleTemplate{
		{
			ID:      "coordinator",
			Name:    locales.T("Coordinator"),
			Purpose: locales.T("Coordinates tasks across all projects, tracks progress, runs workspace briefings, and remembers standing rules."),
			Avatar:  "blob:blue",
		},
		{
			ID:      "reviewer",
			Name:    locales.T("Code Reviewer"),
			Purpose: locales.T("Reviews recent changes across projects for regressions, edge cases, and missing tests before shipping."),
			Avatar:  "shield:violet",
		},
		{
			ID:      "researcher",
			Name:    locales.T("Researcher"),
			Purpose: locales.T("Investigates bugs, logs, and architecture questions across repositories and summarizes verified findings."),
			Avatar:  "sparkle:cyan",
		},
		{
			ID:      "ops",
			Name:    locales.T("Release & Ops"),
			Purpose: locales.T("Tracks dirty branches, release readiness, failing checks, and follow-up work across projects."),
			Avatar:  "hex:orange",
		},
	}
}

var botAvatarPalette = map[string]core.Color{
	"blue":    core.RGB(0x3b82f6),
	"violet":  core.RGB(0x8b5cf6),
	"cyan":    core.RGB(0x06b6d4),
	"orange":  core.RGB(0xf97316),
	"green":   core.RGB(0x22c55e),
	"magenta": core.RGB(0xec4899),
	"teal":    core.RGB(0x14b8a6),
	"indigo":  core.RGB(0x6366f1),
}

var botAvatarOrder = []core.Color{
	core.RGB(0x3b82f6),
	core.RGB(0x8b5cf6),
	core.RGB(0x06b6d4),
	core.RGB(0xf97316),
	core.RGB(0x22c55e),
	core.RGB(0xec4899),
	core.RGB(0x14b8a6),
	core.RGB(0x6366f1),
}

func botAvatarColor(spec, seed string) core.Color {
	if _, colorKey, ok := strings.Cut(spec, ":"); ok {
		if c, exists := botAvatarPalette[colorKey]; exists {
			return c
		}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(seed))
	return botAvatarOrder[int(h.Sum32())%len(botAvatarOrder)]
}

// BotAvatar renders a deterministic circular avatar badge for a bot or bot group.
func BotAvatar(cx *core.Scope, v bot.View, size core.Points) core.Node {
	seed := v.Name
	if seed == "" {
		seed = v.ID
	}
	bg := botAvatarColor(v.Avatar, seed)
	fg := core.RGB(0xffffff)
	group := len(v.Members) > 0

	var child core.Node
	if group {
		child = Icon("message-circle", size*0.54, func() core.Color { return fg })
	} else {
		label := strings.TrimSpace(v.Name)
		if i := strings.LastIndex(label, " · "); i >= 0 {
			label = strings.TrimSpace(label[i+len(" · "):])
		}
		initial, _ := utf8.DecodeRuneInString(label)
		if !unicode.IsLetter(initial) && !unicode.IsNumber(initial) {
			child = Icon("user-circle", size*0.60, func() core.Color { return fg })
		} else {
			child = core.Text{
				Content: string(unicode.ToUpper(initial)),
				Style:   core.Style{FontSize: size * 0.44, FontWeight: core.FontWeightSemibold, Color: fg},
			}
		}
	}
	return core.View{
		Style: core.Style{
			Width: core.Pt(size), Height: core.Pt(size), FlexShrink: core.NoShrink,
			CornerRadius: size / 2, Background: bg,
			AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{child},
	}
}
