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
	BotAvatarBySpec("", name, name, group, false, size, bg, fg)
}

// BotAvatarInitials renders the classic circular initial or group glyph badge.
func BotAvatarInitials(name string, group bool, size float32, bg, fg s.Color) {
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

// BotAvatarView renders a bot's configured geometric avatar (or fallback).
func BotAvatarView(v bot.View, size float32) {
	BotAvatarViewTone(v, size, Chosen, Ink)
}

// BotAvatarViewTone renders a bot's configured avatar using explicit initials
// fallback colors when the bot uses initials or is an uncustomized group.
func BotAvatarViewTone(v bot.View, size float32, bg, fg s.Color) {
	seed := v.Name
	if seed == "" {
		seed = v.ID
	}
	BotAvatarBySpec(v.Avatar, seed, v.Name, len(v.Members) > 0, v.Builtin, size, bg, fg)
}

// BotRoleTemplate is a 1-click starter template for creating a new bot.
type BotRoleTemplate struct {
	ID, Name, Purpose, Avatar string
}

// BotRoleTemplates returns concise preset roles so users can create a useful
// specialist bot in one click instead of writing SOUL.md from scratch.
func BotRoleTemplates() []BotRoleTemplate {
	return []BotRoleTemplate{
		{
			ID:      "coordinator",
			Name:    tr("Coordinator"),
			Purpose: tr("Coordinates tasks across all projects, tracks progress, runs workspace briefings, and remembers standing rules."),
			Avatar:  "blob:blue",
		},
		{
			ID:      "reviewer",
			Name:    tr("Code Reviewer"),
			Purpose: tr("Reviews recent changes across projects for regressions, edge cases, and missing tests before shipping."),
			Avatar:  "shield:violet",
		},
		{
			ID:      "researcher",
			Name:    tr("Researcher"),
			Purpose: tr("Investigates bugs, logs, and architecture questions across repositories and summarizes verified findings."),
			Avatar:  "sparkle:cyan",
		},
		{
			ID:      "ops",
			Name:    tr("Release & Ops"),
			Purpose: tr("Tracks dirty branches, release readiness, failing checks, and follow-up work across projects."),
			Avatar:  "hex:orange",
		},
	}
}

type botStarterChip struct {
	label, prompt string
}

func botStarterChips(b bot.View, views []bot.View) []botStarterChip {
	if b.Paused {
		return nil
	}
	if len(b.Members) > 0 {
		members := bot.EligibleRoles(views, b.HomePath)
		if len(members) == 0 {
			return nil
		}
		var names []string
		for _, m := range members {
			names = append(names, "@"+m.Name)
		}
		all := strings.Join(names, " ")
		return []botStarterChip{
			{label: tr("Ask the team"), prompt: all + " "},
			{label: tr("Review recent changes"), prompt: all + " " + tr("Review recent changes and flag any risks or missing tests.")},
		}
	}
	return []botStarterChip{
		{
			label:  tr("Workspace briefing"),
			prompt: tr("Give me a quick briefing across all my projects: dirty branches, unpushed commits, waiting conversations, and active or failed tasks."),
		},
		{
			label:  tr("Check pending work"),
			prompt: tr("Which delegated tasks or conversations need my attention right now?"),
		},
		{
			label:  tr("Delegate a task"),
			prompt: tr("Delegate this to the right project: "),
		},
	}
}

func BotWelcome(b bot.View, views []bot.View, font float32) {
	BotWelcomeInteractive(b, views, font, false, nil)
}

func BotWelcomeInteractive(b bot.View, views []bot.View, font float32, mobile bool, onPrompt func(string)) {
	lookX := ui.NewSignal(float32(0))
	lookY := ui.NewSignal(float32(0))
	var colBounds ui.Rect
	col := ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(16, 24))
	if !mobile && !b.Paused {
		col.Draw(func(_ *ui.Painter, r ui.Rect) {
			colBounds = r
		})
		col.OnPointerMove(func(x, y float32) {
			w, h := colBounds.W, colBounds.H
			if w <= 0 {
				w = 680
			}
			if h <= 0 {
				h = 440
			}
			cx := colBounds.X + w/2
			cy := colBounds.Y + h*0.38
			// Gentle normalized gaze across the welcome canvas.
			lookX.Set(clampF32((x-cx)/(w*0.35), -1, 1))
			lookY.Set(clampF32((y-cy)/(h*0.35), -1, 1))
		})
		col.OnHover(func(over bool) {
			if !over {
				lookX.Set(0)
				lookY.Set(0)
			}
		})
	}
	col.Children(func() {
		seed := b.Name
		if seed == "" {
			seed = b.ID
		}
		if spec, useMascot := bot.ParseAvatar(b.Avatar, seed, b.Builtin); useMascot && (len(b.Members) == 0 || strings.TrimSpace(b.Avatar) != "") && !b.Paused {
			if mobile {
				BotAvatarHero(spec.Shape, spec.Color, 64, nil, nil, false)
			} else {
				BotAvatarHero(spec.Shape, spec.Color, 64, lookX, lookY, false)
			}
		} else {
			BotAvatarView(b, 58)
		}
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
			ui.Text(detail).Style(s.FontSize(font), s.TextColor(Muted), s.MaxWidth(480), s.MaxLines(3), s.Ellipsis("…"), s.TextAlign(s.Center))
		}
		if onPrompt != nil {
			if chips := botStarterChips(b, views); len(chips) > 0 {
				minH := float32(32)
				padX := float32(12)
				radius := float32(16)
				chipFont := font - 1.5
				if mobile {
					minH = 44
					padX = 14
					radius = 22
					chipFont = font - 2
				}
				ui.Row().Style(s.Wrap(true), s.Justify(s.Center), s.Gap(8), s.MaxWidth(520), s.Margin(8, 0, 0, 0)).Children(func() {
					for i, ch := range chips {
						i, ch := i, ch
						btn := ui.ButtonBase().Key(strings.Join([]string{"bot-starter", b.ID, ch.label}, ":")).Label(ch.label).Style(
							s.Direction(s.Horizontal),
							s.MinHeight(minH),
							s.Padding(0, padX, 0, padX),
							s.Radius(radius),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Background(Panel),
							s.BorderWidth(1),
							s.BorderColor(Line),
							s.Cursor(s.CursorPointer),
							s.Pressed(s.Background(Pressed)),
							HoverColors,
						)
						if !mobile {
							btn.Style(s.Hover(s.Background(Hover)))
						} else {
							PressScale(btn)
						}
						btn.Children(func() {
							ui.Text(ch.label).Style(s.FontSize(chipFont), s.FontWeight(500), s.TextColor(Ink), s.SingleLine(true))
						})
						_ = i
						btn.OnClick(func() { onPrompt(ch.prompt) })
					}
				})
			}
		}
	})
}

// BotAvatarPicker renders the built-in geometric shape × color picker (shared
// by Desktop and Mobile Bot Create / Detail views).
func BotAvatarPicker(selected, seed, name string, group, builtin, disabled, mobile bool, onPick func(string)) {
	curSpec, useMascot := bot.ParseAvatar(selected, seed, builtin)
	if !useMascot {
		curSpec = bot.DefaultAvatarFor(seed)
	}
	shapeCell := float32(40)
	shapeIcon := float32(28)
	swatchCell := float32(28)
	swatchDot := float32(18)
	if mobile {
		shapeCell = 46
		shapeIcon = 30
		swatchCell = 36
		swatchDot = 22
	}

	lookX := ui.NewSignal(float32(0))
	lookY := ui.NewSignal(float32(0))
	var pickerBounds ui.Rect
	root := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(12))
	if !mobile {
		root.Draw(func(_ *ui.Painter, r ui.Rect) {
			pickerBounds = r
		})
		root.OnPointerMove(func(x, y float32) {
			w, h := pickerBounds.W, pickerBounds.H
			if w <= 0 {
				w = 320
			}
			if h <= 0 {
				h = 180
			}
			// Anchor gaze origin on the 54x54 live preview mascot at top-left.
			cx := pickerBounds.X + 27
			cy := pickerBounds.Y + 31
			lookX.Set(clampF32((x-cx)/(w*0.55), -1, 1))
			lookY.Set(clampF32((y-cy)/(h*0.55), -1, 1))
		})
		root.OnHover(func(over bool) {
			if !over {
				lookX.Set(0)
				lookY.Set(0)
			}
		})
	}
	root.Children(func() {
		// Live animated preview stage (tracks cursor across picker, click/poke to pet).
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(4, 0, 2, 0)).Children(func() {
			if useMascot {
				if mobile {
					BotAvatarHero(curSpec.Shape, curSpec.Color, 54, nil, nil, false)
				} else {
					BotAvatarHero(curSpec.Shape, curSpec.Color, 54, lookX, lookY, false)
				}
			} else {
				labelName := name
				if strings.TrimSpace(labelName) == "" {
					labelName = "A"
				}
				BotAvatarInitials(labelName, group, 54, Chosen, Ink)
			}
			// Color swatches row beside live preview
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				for _, ck := range bot.AvatarColors {
					ck := ck
					active := useMascot && curSpec.Color == ck
					btn := ui.ButtonBase().Key("av-color:"+ck).Label(ck).Disabled(disabled).Style(
						s.Width(swatchCell),
						s.Height(swatchCell),
						s.Radius(swatchCell/2),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						HoverColors,
					)
					if active {
						btn.Style(s.BorderWidth(2), s.BorderColor(Accent))
					} else if !mobile {
						btn.Style(s.Hover(s.Background(Hover)))
					}
					btn.Children(func() {
						ui.Box().Style(s.Width(swatchDot), s.Height(swatchDot), s.Radius(swatchDot/2), s.Background(BotAvatarColor(ck)), s.BorderWidth(1), s.BorderColor(Line))
					})
					btn.OnClick(func() {
						onPick(bot.FormatAvatar(curSpec.Shape, ck))
					})
				}
			})
		})
		// Shape grid
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			for _, sh := range bot.AvatarShapes {
				sh := sh
				active := useMascot && curSpec.Shape == sh
				btn := ui.ButtonBase().Key("av-shape:"+sh).Label(sh).Disabled(disabled).Style(
					s.Width(shapeCell),
					s.Height(shapeCell),
					s.Radius(10),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					HoverColors,
				)
				if active {
					btn.Style(s.Background(Chosen), s.BorderWidth(1.5), s.BorderColor(Accent))
				} else if !mobile {
					btn.Style(s.Hover(s.Background(Hover)))
				}
				btn.Children(func() {
					BotAvatarIcon(sh, curSpec.Color, shapeIcon)
				})
				btn.OnClick(func() {
					onPick(bot.FormatAvatar(sh, curSpec.Color))
				})
			}
			// Initials fallback option
			initActive := !useMascot
			initBtn := ui.ButtonBase().Key("av-initials").Label(tr("Initials")).Disabled(disabled).Style(
				s.Width(shapeCell),
				s.Height(shapeCell),
				s.Radius(10),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				HoverColors,
			)
			if initActive {
				initBtn.Style(s.Background(Chosen), s.BorderWidth(1.5), s.BorderColor(Accent))
			} else if !mobile {
				initBtn.Style(s.Hover(s.Background(Hover)))
			}
			initBtn.Children(func() {
				labelName := name
				if strings.TrimSpace(labelName) == "" {
					labelName = "A"
				}
				BotAvatarInitials(labelName, group, shapeIcon, Chosen, Ink)
			})
			initBtn.OnClick(func() {
				onPick(bot.AvatarInitials)
			})
		})
	})
}
