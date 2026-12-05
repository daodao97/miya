package widgets

import (
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/uiruntime"
)

// Colors the desktop views share beyond those in view_style.go, set with
// the rest by ApplyDesktopPalette.
var Border = ui.Hex("#d8dae0")

var Subtle = ui.Hex("#f4f5f7")

var SelectedBg = ui.Hex("#eceef2")

var Pressed = ui.Hex("#e4e6eb")

var Faint = ui.Hex("#8e939e")

var WarnBg = ui.Hex("#fbf6ea")

var WarnLine = ui.Hex("#eadfc4")

var WarnInk = ui.Hex("#b7791f")

var RiskInk = ui.Hex("#c2541a")

var Success = ui.Hex("#2f8f5b")

var SendHover = ui.Hex("#383a40")

var LinkInk = ui.Hex("#007aff")

var CodeBorder = ui.Hex("#e5e7eb")

var AddedBg = ui.Hex("#eaf7ee")

var FailedBg = ui.Hex("#ffebe9")

var HunkBg = ui.Hex("#edf5ff")

var FocusShadow = ui.RGBA(0, 122, 255, 0.14)

// Accent is the system blue; UserBubble the tint of it that the person's
// messages sit on in a chat.
var Accent = ui.Hex("#007aff")
var UserBubble = ui.Hex("#e5f0ff")

// DesktopPalette holds the desktop's colors for one appearance.
type DesktopPalette struct {
	Canvas, side, panel, Ink, Muted, Line, Hover, pressed, chosen, bubble ui.Color
	border, Subtle, selected, faint, warnBg, warnLine, WarnInk, riskInk   ui.Color
	success, sendHover, Danger, failed, shadow, link, accent              ui.Color
	codeBg, codeInk, codeBorder                                           ui.Color
	added, addedBg, failedBg, hunk, hunkBg, focusShadow                   ui.Color
}

var DesktopLight = DesktopPalette{
	Canvas: ui.Hex("#ffffff"), side: ui.Hex("#f7f7f8"), panel: ui.Hex("#ffffff"), Ink: ui.Hex("#1c1d20"), Muted: ui.Hex("#6e727b"),
	Line: ui.Hex("#e6e7eb"), Hover: ui.Hex("#eeeff2"), pressed: ui.Hex("#e4e6eb"), chosen: ui.Hex("#e9ebef"), bubble: ui.Hex("#f3f4f6"),
	border: ui.Hex("#d8dae0"), Subtle: ui.Hex("#f5f6f8"), selected: ui.Hex("#eceef2"), faint: ui.Hex("#8e939e"),
	warnBg: ui.Hex("#fbf6ea"), warnLine: ui.Hex("#eadfc4"), WarnInk: ui.Hex("#b7791f"), riskInk: ui.Hex("#c2541a"),
	success: ui.Hex("#2f8f5b"), sendHover: ui.Hex("#383a40"), Danger: ui.Hex("#c62828"), failed: ui.Hex("#cf222e"), shadow: ui.RGBA(0, 0, 0, 0.12),
	link: ui.Hex("#007aff"), accent: ui.Hex("#007aff"),
	codeBg: ui.Hex("#f6f7f9"), codeInk: ui.Hex("#24292f"), codeBorder: ui.Hex("#e5e7eb"),
	added: ui.Hex("#1a7f37"), addedBg: ui.Hex("#eaf7ee"), failedBg: ui.Hex("#ffebe9"), hunk: ui.Hex("#0969da"), hunkBg: ui.Hex("#edf5ff"),
	focusShadow: ui.RGBA(0, 122, 255, 0.14),
}

var DesktopDark = DesktopPalette{
	Canvas: ui.Hex("#1a1a1d"), side: ui.Hex("#131316"), panel: ui.Hex("#202024"), Ink: ui.Hex("#ededf0"), Muted: ui.Hex("#93969f"),
	Line: ui.Hex("#2c2d33"), Hover: ui.Hex("#28292f"), pressed: ui.Hex("#32333b"), chosen: ui.Hex("#2e2f36"), bubble: ui.Hex("#26272c"),
	border: ui.Hex("#393a42"), Subtle: ui.Hex("#212227"), selected: ui.Hex("#2d2e35"), faint: ui.Hex("#7c808d"),
	warnBg: ui.Hex("#2b2618"), warnLine: ui.Hex("#4a3f22"), WarnInk: ui.Hex("#e5a94c"), riskInk: ui.Hex("#f0884d"),
	success: ui.Hex("#4cc38a"), sendHover: ui.Hex("#d4d6dc"), Danger: ui.Hex("#f87171"), failed: ui.Hex("#f87171"), shadow: ui.RGBA(0, 0, 0, 0.48),
	link: ui.Hex("#0a84ff"), accent: ui.Hex("#0a84ff"),
	codeBg: ui.Hex("#141518"), codeInk: ui.Hex("#d4d8e1"), codeBorder: ui.Hex("#2a2c33"),
	added: ui.Hex("#56d364"), addedBg: ui.Hex("#152b1d"), failedBg: ui.Hex("#31191a"), hunk: ui.Hex("#79c0ff"), hunkBg: ui.Hex("#152438"),
	focusShadow: ui.RGBA(10, 132, 255, 0.24),
}

// ApplyDesktopPalette sets the shared colors for an appearance and returns
// the theme of it, which the Markdown, editor and diff views follow.
func ApplyDesktopPalette(dark bool) *ui.Theme {
	p, t := DesktopLight, *ui.LightTheme()
	if dark {
		p, t = DesktopDark, *ui.DarkTheme()
	}
	Canvas, Side, Panel, Ink, Muted, Line = p.Canvas, p.side, p.panel, p.Ink, p.Muted, p.Line
	Hover, Pressed, Chosen, Bubble, Danger, Failed, Shadow = p.Hover, p.pressed, p.chosen, p.bubble, p.Danger, p.failed, p.shadow
	Border, Subtle, SelectedBg, Faint = p.border, p.Subtle, p.selected, p.faint
	WarnBg, WarnLine, WarnInk, RiskInk, Success, SendHover = p.warnBg, p.warnLine, p.WarnInk, p.riskInk, p.success, p.sendHover
	CodeBg, CodeInk, CodeBorder = p.codeBg, p.codeInk, p.codeBorder
	Added, AddedBg, FailedBg, Hunk, HunkBg = p.added, p.addedBg, p.failedBg, p.hunk, p.hunkBg
	LinkInk, FocusShadow = p.link, p.focusShadow
	Accent, UserBubble = p.accent, p.accent.Mix(p.Canvas, 0.88)
	if dark {
		UserBubble = p.accent.Mix(p.Canvas, 0.72)
	}
	t.Background, t.Surface, t.SurfaceHover, t.Border = p.Canvas, p.bubble, p.Hover, p.Line
	t.Text, t.TextMuted, t.Danger = p.Ink, p.Muted, p.Danger
	t.Accent, t.AccentHover, t.AccentText = p.Ink, p.Ink.Mix(p.Canvas, 0.15), p.Canvas
	t.FontSize = 13
	return &t
}

// systemDark is the system's appearance, kept by mygo.Theme's updates so a
// frame never asks the system.
var SystemDark atomic.Bool

func ThemeSource(appearance string) mygo.ThemeSource {
	switch appearance {
	case "light":
		return mygo.ThemeLight
	case "dark":
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}

// watchSystemAppearance follows the system's appearance once the app runs.
func WatchSystemAppearance() {
	SystemDark.Store(mygo.Theme.IsDark())
	mygo.Theme.OnUpdated(func() {
		SystemDark.Store(mygo.Theme.IsDark())
		uiruntime.Invalidate()
	})
}
