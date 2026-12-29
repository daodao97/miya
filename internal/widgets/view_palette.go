package widgets

import (
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/uiruntime"
)

// Colors the desktop views share beyond those in view_style.go. Each is a
// style.LightDark token that resolves at paint time against the active theme.
var Border = s.LightDark(DesktopLight.border, DesktopDark.border)

var Subtle = s.LightDark(DesktopLight.Subtle, DesktopDark.Subtle)

var SelectedBg = s.LightDark(DesktopLight.selected, DesktopDark.selected)

var Pressed = s.LightDark(DesktopLight.pressed, DesktopDark.pressed)

var Faint = s.LightDark(DesktopLight.faint, DesktopDark.faint)

var WarnBg = s.LightDark(DesktopLight.warnBg, DesktopDark.warnBg)

var WarnLine = s.LightDark(DesktopLight.warnLine, DesktopDark.warnLine)

var WarnInk = s.LightDark(DesktopLight.WarnInk, DesktopDark.WarnInk)

var RiskInk = s.LightDark(DesktopLight.riskInk, DesktopDark.riskInk)

var Success = s.LightDark(DesktopLight.success, DesktopDark.success)

var SendHover = s.LightDark(DesktopLight.sendHover, DesktopDark.sendHover)

// LinkInk and ActionFill are the text and filled-control variants of the
// blue accent. Small labels need more contrast than a standalone glyph.
var LinkInk = s.LightDark(DesktopLight.link, DesktopDark.link)

var ActionFill = s.LightDark(DesktopLight.actionFill, DesktopDark.actionFill)

var ActionHover = ActionFill.Mix(s.RGB(0, 0, 0), 0.09)

var ActionPressed = ActionFill.Mix(s.RGB(0, 0, 0), 0.17)

var OnAction = s.RGB(255, 255, 255)

var NavigationSelection = s.LightDark(DesktopLight.accent.Alpha(0.10), DesktopDark.accent.Alpha(0.20))

var CodeBorder = s.LightDark(DesktopLight.codeBorder, DesktopDark.codeBorder)

var AddedBg = s.LightDark(DesktopLight.addedBg, DesktopDark.addedBg)

var FailedBg = s.LightDark(DesktopLight.failedBg, DesktopDark.failedBg)

var HunkBg = s.LightDark(DesktopLight.hunkBg, DesktopDark.hunkBg)

var FocusShadow = s.LightDark(DesktopLight.focusShadow, DesktopDark.focusShadow)

// Tiling workspace tokens: recessed tray behind floating pane cards,
// placeholder slot during drag-to-reorder, restrained active pane ring,
// and subtle tint over macOS sidebar vibrancy for guaranteed contrast.
var TileTray = s.LightDark(DesktopLight.tileTray, DesktopDark.tileTray)

var TileSlot = s.LightDark(DesktopLight.tileSlot, DesktopDark.tileSlot)

var TileFocusBorder = s.LightDark(DesktopLight.accent.Alpha(0.55), DesktopDark.accent.Alpha(0.65))

var SidebarVibrancyTint = s.LightDark(s.RGBA(255, 255, 255, 0.42), s.RGBA(18, 18, 22, 0.42))

// Accent is the system blue.
var Accent = s.LightDark(DesktopLight.accent, DesktopDark.accent)

var SegmentedTrack = s.LightDark(DesktopLight.segmentedTrack, DesktopDark.segmentedTrack)

var SegmentedThumb = s.LightDark(DesktopLight.segmentedThumb, DesktopDark.segmentedThumb)

// Heatmap intensity tokens (level 0 empty through level 4 peak).
var (
	Heat0 = s.LightDark(DesktopLight.heat0, DesktopDark.heat0)
	Heat1 = s.LightDark(DesktopLight.heat1, DesktopDark.heat1)
	Heat2 = s.LightDark(DesktopLight.heat2, DesktopDark.heat2)
	Heat3 = s.LightDark(DesktopLight.heat3, DesktopDark.heat3)
	Heat4 = s.LightDark(DesktopLight.heat4, DesktopDark.heat4)
)

// DesktopPalette holds the desktop's colors for one appearance.
type DesktopPalette struct {
	Canvas, side, panel, Ink, Muted, Line, Hover, pressed, chosen, bubble s.Color
	border, Subtle, selected, faint, warnBg, warnLine, WarnInk, riskInk   s.Color
	success, sendHover, Danger, failed, shadow, link, accent, actionFill  s.Color
	codeBg, codeInk, codeBorder                                           s.Color
	added, addedBg, failedBg, hunk, hunkBg, focusShadow                   s.Color
	segmentedTrack, segmentedThumb                                        s.Color
	tileTray, tileSlot                                                    s.Color
	heat0, heat1, heat2, heat3, heat4                                     s.Color
}

var DesktopLight = DesktopPalette{
	Canvas: s.Hex("#ffffff"), side: s.Hex("#f7f7f8"), panel: s.Hex("#ffffff"), Ink: s.Hex("#1c1d20"), Muted: s.Hex("#5a5f69"),
	Line: s.Hex("#e6e7eb"), Hover: s.Hex("#eeeff2"), pressed: s.Hex("#e4e6eb"), chosen: s.Hex("#e9ebef"), bubble: s.Hex("#f3f4f6"),
	border: s.Hex("#d8dae0"), Subtle: s.Hex("#f5f6f8"), selected: s.Hex("#eceef2"), faint: s.Hex("#636772"),
	warnBg: s.Hex("#fbf6ea"), warnLine: s.Hex("#eadfc4"), WarnInk: s.Hex("#855000"), riskInk: s.Hex("#994301"),
	success: s.Hex("#18693b"), sendHover: s.Hex("#383a40"), Danger: s.Hex("#b1202b"), failed: s.Hex("#cf222e"), shadow: s.RGBA(0, 0, 0, 0.12),
	link: s.Hex("#005aba"), accent: s.Hex("#007aff"), actionFill: s.Hex("#0064d4"),
	codeBg: s.Hex("#f6f7f9"), codeInk: s.Hex("#24292f"), codeBorder: s.Hex("#e5e7eb"),
	added: s.Hex("#1a7f37"), addedBg: s.Hex("#eaf7ee"), failedBg: s.Hex("#ffebe9"), hunk: s.Hex("#0969da"), hunkBg: s.Hex("#edf5ff"),
	focusShadow:    s.RGBA(0, 122, 255, 0.14),
	segmentedTrack: s.Hex("#eff0f3"), segmentedThumb: s.Hex("#ffffff"),
	tileTray: s.Hex("#eceef2"), tileSlot: s.RGBA(0, 0, 0, 0.045),
	heat0: s.Hex("#eef0f4"), heat1: s.Hex("#c6e9d4"), heat2: s.Hex("#7fd1a2"), heat3: s.Hex("#3dae71"), heat4: s.Hex("#1f7a49"),
}

var DesktopDark = DesktopPalette{
	Canvas: s.Hex("#1a1a1d"), side: s.Hex("#131316"), panel: s.Hex("#202024"), Ink: s.Hex("#ededf0"), Muted: s.Hex("#adafb9"),
	Line: s.Hex("#2c2d33"), Hover: s.Hex("#28292f"), pressed: s.Hex("#32333b"), chosen: s.Hex("#2e2f36"), bubble: s.Hex("#26272c"),
	border: s.Hex("#393a42"), Subtle: s.Hex("#212227"), selected: s.Hex("#2d2e35"), faint: s.Hex("#a0a4ae"),
	warnBg: s.Hex("#2b2618"), warnLine: s.Hex("#4a3f22"), WarnInk: s.Hex("#f5b95c"), riskInk: s.Hex("#f0884d"),
	success: s.Hex("#4cc38a"), sendHover: s.Hex("#d4d6dc"), Danger: s.Hex("#ff8484"), failed: s.Hex("#f87171"), shadow: s.RGBA(0, 0, 0, 0.48),
	link: s.Hex("#64b2ff"), accent: s.Hex("#0a84ff"), actionFill: s.Hex("#096bda"),
	codeBg: s.Hex("#141518"), codeInk: s.Hex("#d4d8e1"), codeBorder: s.Hex("#2a2c33"),
	added: s.Hex("#56d364"), addedBg: s.Hex("#152b1d"), failedBg: s.Hex("#31191a"), hunk: s.Hex("#79c0ff"), hunkBg: s.Hex("#152438"),
	focusShadow:    s.RGBA(10, 132, 255, 0.24),
	segmentedTrack: s.Hex("#131316"), segmentedThumb: s.Hex("#2e2f36"),
	tileTray: s.Hex("#111114"), tileSlot: s.RGBA(255, 255, 255, 0.045),
	heat0: s.Hex("#27282e"), heat1: s.Hex("#193d2b"), heat2: s.Hex("#216241"), heat3: s.Hex("#2f8e5d"), heat4: s.Hex("#4cc38a"),
}

// ApplyActionPalette keeps built-in controls and custom actions consistent
// through hover and press, including when the appearance changes.
func ApplyActionPalette(t *ui.Theme) {
	t.Accent, t.AccentText = t.Resolve(ActionFill), OnAction
	t.AccentHover, t.AccentPressed = t.Resolve(ActionHover), t.Resolve(ActionPressed)
}

// ApplyDesktopPalette returns the theme for an appearance, which the Markdown,
// editor, diff views and LightDark color tokens follow.
func ApplyDesktopPalette(dark bool) *ui.Theme {
	Canvas = s.LightDark(DesktopLight.Canvas, DesktopDark.Canvas)
	Side = s.LightDark(DesktopLight.side, DesktopDark.side)
	Panel = s.LightDark(DesktopLight.panel, DesktopDark.panel)
	Ink = s.LightDark(DesktopLight.Ink, DesktopDark.Ink)
	Muted = s.LightDark(DesktopLight.Muted, DesktopDark.Muted)
	Line = s.LightDark(DesktopLight.Line, DesktopDark.Line)
	Hover = s.LightDark(DesktopLight.Hover, DesktopDark.Hover)
	Chosen = s.LightDark(DesktopLight.chosen, DesktopDark.chosen)
	Bubble = s.LightDark(DesktopLight.bubble, DesktopDark.bubble)
	Danger = s.LightDark(DesktopLight.Danger, DesktopDark.Danger)
	return DesktopTheme(dark)
}

// DesktopTheme builds a theme for a separate window, such as the usage
// panel, without resetting the main window's shared color tokens.
func DesktopTheme(dark bool) *ui.Theme {
	p, t := DesktopLight, ui.LightTheme()
	if dark {
		p, t = DesktopDark, ui.DarkTheme()
	}
	t.Background, t.Surface, t.SurfaceHover, t.Border = p.Canvas, p.bubble, p.Hover, p.Line
	t.Text, t.TextMuted, t.Danger = p.Ink, p.Muted, p.Danger
	ApplyActionPalette(t)
	t.Success, t.Warning = p.success, p.WarnInk
	t.FontSize = 13
	return t
}

// SystemDark is the system's appearance, kept by mygo.Theme's updates so a
// frame never asks the system. SystemDarkSignal mirrors it on the UI thread.
var SystemDark atomic.Bool

var SystemDarkSignal = ui.NewSignal(false)

func ThemeSource(appearance string) mygo.ThemeSource {
	switch appearance {
	case "light":
		return mygo.ThemeLight
	case "dark":
		return mygo.ThemeDark
	}
	return mygo.ThemeSystem
}

// WatchSystemAppearance follows the system's appearance once the app runs.
func WatchSystemAppearance() {
	dark := mygo.Theme.IsDark()
	SystemDark.Store(dark)
	uiruntime.RunOnMain(func() { SystemDarkSignal.Set(dark) })
	mygo.Theme.OnUpdated(func() {
		dark := mygo.Theme.IsDark()
		SystemDark.Store(dark)
		uiruntime.RunOnMain(func() { SystemDarkSignal.Set(dark) })
	})
}

func (p DesktopPalette) AccentColor() s.Color { return p.accent }
