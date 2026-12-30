// Package render draws OpenUI Lang 1.0 component trees as native MyGo views
// following Miya's macOS and iOS Apple HIG design tokens.
package render

import (
	"math"
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/widgets"
)

// Semantic chart series palette (restrained Apple HIG tones, Light/Dark aware,
// strictly avoiding neon glows or blue-purple gradients).
var chartLightPalette = [6]s.Color{
	s.Hex("#007aff"), // chart1: system blue
	s.Hex("#2f8f5b"), // chart2: emerald green
	s.Hex("#d97706"), // chart3: warm amber
	s.Hex("#dc2626"), // chart4: coral red
	s.Hex("#5856d6"), // chart5: system indigo
	s.Hex("#0d9488"), // chart6: muted teal
}

var chartDarkPalette = [6]s.Color{
	s.Hex("#0a84ff"), // chart1: system blue dark
	s.Hex("#4cc38a"), // chart2: emerald green dark
	s.Hex("#f59e0b"), // chart3: warm amber dark
	s.Hex("#f87171"), // chart4: coral red dark
	s.Hex("#7d7aff"), // chart5: system indigo dark
	s.Hex("#2dd4bf"), // chart6: muted teal dark
}

func chartSeriesColor(index int, dark bool) s.Color {
	idx := ((index % 6) + 6) % 6
	if dark {
		return chartDarkPalette[idx]
	}
	return chartLightPalette[idx]
}

// resolveSemanticColor resolves OpenUI color tokens ("ink", "muted", "faint",
// "surface", "info", "success", "warning", "danger", "purple", "pink",
// "chart1".."chart6", or "#hex") for text/stroke (asBg=false) or soft background
// tints (asBg=true).
func resolveSemanticColor(name string, dark bool, asBg bool) (s.Color, bool) {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return s.Color{}, false
	}
	if strings.HasPrefix(name, "#") {
		if c, ok := parseHexColor(name); ok {
			if asBg {
				return c.Alpha(0.14), true
			}
			return c, true
		}
		return s.Color{}, false
	}

	switch name {
	case "ink", "neutral", "default":
		if asBg {
			if dark {
				return s.Hex("#26272c"), true
			}
			return s.Hex("#f3f4f6"), true
		}
		if dark {
			return s.Hex("#ededf0"), true
		}
		return s.Hex("#1c1d20"), true

	case "muted", "secondary":
		if asBg {
			if dark {
				return s.Hex("#212227"), true
			}
			return s.Hex("#f5f6f8"), true
		}
		if dark {
			return s.Hex("#93969f"), true
		}
		return s.Hex("#6e727b"), true

	case "faint":
		if asBg {
			if dark {
				return s.Hex("#1c1d22"), true
			}
			return s.Hex("#f7f7f8"), true
		}
		if dark {
			return s.Hex("#7c808d"), true
		}
		return s.Hex("#8e939e"), true

	case "surface":
		if dark {
			return s.Hex("#212227"), true
		}
		return s.Hex("#f5f6f8"), true

	case "info", "primary", "accent", "blue":
		fg := chartSeriesColor(0, dark)
		if asBg {
			if dark {
				return fg.Alpha(0.18), true
			}
			return fg.Alpha(0.11), true
		}
		return fg, true

	case "success", "green", "ok":
		fg := chartSeriesColor(1, dark)
		if asBg {
			if dark {
				return fg.Alpha(0.18), true
			}
			return fg.Alpha(0.12), true
		}
		return fg, true

	case "warning", "warn", "amber":
		if asBg {
			if dark {
				return s.Hex("#2b2618"), true
			}
			return s.Hex("#fbf6ea"), true
		}
		if dark {
			return s.Hex("#e5a94c"), true
		}
		return s.Hex("#b7791f"), true

	case "danger", "error", "destructive", "red":
		fg := chartSeriesColor(3, dark)
		if asBg {
			if dark {
				return s.Hex("#31191a"), true
			}
			return s.Hex("#ffebe9"), true
		}
		return fg, true

	case "purple", "indigo":
		fg := chartSeriesColor(4, dark)
		if asBg {
			if dark {
				return fg.Alpha(0.18), true
			}
			return fg.Alpha(0.11), true
		}
		return fg, true

	case "pink":
		fg := s.Hex("#db2777")
		if dark {
			fg = s.Hex("#f472b6")
		}
		if asBg {
			return fg.Alpha(0.14), true
		}
		return fg, true

	case "chart1", "chart2", "chart3", "chart4", "chart5", "chart6":
		idx := int(name[len(name)-1] - '1')
		fg := chartSeriesColor(idx, dark)
		if asBg {
			return fg.Alpha(0.15), true
		}
		return fg, true
	}
	return s.Color{}, false
}

func parseHexColor(raw string) (s.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) != 6 && len(h) != 8 {
		return s.Color{}, false
	}
	if _, err := strconv.ParseUint(h, 16, 64); err != nil {
		return s.Color{}, false
	}
	return s.Hex("#" + h), true
}

// embeddedTablerIcons is the exact allowlist of SVGs in internal/widgets/assets/icons/
// so widgets.Icon never panics on unbundled Lucide names.
var embeddedTablerIcons = map[string]bool{
	"alert-circle": true, "apps": true, "archive": true, "arrow-left": true,
	"arrow-right": true, "arrow-up-right": true, "arrow-up": true, "book": true,
	"brain": true, "brand-openai": true, "bug": true, "bulb": true, "chart-bar": true, "check": true,
	"chevron-down": true, "chevron-left": true, "chevron-right": true, "claude-code": true,
	"clock": true, "code": true, "copy": true, "device-desktop": true,
	"device-floppy": true, "device-gamepad-2": true, "device-mobile": true, "devices": true, "dots": true,
	"edit": true, "eye": true, "file-code": true, "file-diff": true, "file-plus": true,
	"file-text": true, "file": true, "folder-plus": true, "folder": true,
	"git-branch": true, "git-commit": true, "globe": true, "hand-stop": true,
	"keyboard": true, "language": true, "layout-sidebar-right": true, "layout-sidebar": true,
	"list-check": true, "lock-open": true, "lock": true, "message-circle": true, "messages": true, "microphone": true,
	"paperclip": true, "photo": true, "pi": true, "picture-in-picture": true,
	"player-pause": true, "player-play": true, "plug": true, "plus": true, "pointer": true,
	"refresh": true, "robot": true, "search": true, "server": true, "settings": true,
	"shield-check": true, "shield-exclamation": true, "shield": true, "stack-2": true,
	"terminal-2": true, "trash-2": true, "user-circle": true, "webhook": true,
	"x": true,
}

var lucideToTablerAlias = map[string]string{
	"alert-triangle": "alert-circle",
	"warning":        "alert-circle",
	"lightbulb":      "bulb",
	"sparkles":       "bulb",
	"bar-chart":      "chart-bar",
	"bar-chart-2":    "chart-bar",
	"bar-chart-3":    "chart-bar",
	"trending-up":    "arrow-up-right",
	"external-link":  "arrow-up-right",
	"pencil":         "edit",
	"pen":            "edit",
	"trash":          "trash-2",
	"delete":         "trash-2",
	"terminal":       "terminal-2",
	"play":           "player-play",
	"pause":          "player-pause",
	"rotate-ccw":     "refresh",
	"refresh-cw":     "refresh",
	"save":           "device-floppy",
	"image":          "photo",
	"camera":         "photo",
	"user":           "user-circle",
	"users":          "user-circle",
	"unlock":         "lock-open",
	"close":          "x",
	"more-horizontal": "dots",
	"more-vertical":  "dots",
	"layers":         "stack-2",
	"gamepad":        "device-gamepad-2",
	"laptop":         "device-desktop",
	"smartphone":     "device-mobile",
	"message-square": "message-circle",
}

var vectorSafeIcons = map[string]bool{
	"minus":        true,
	"circle":       true,
	"check-circle": true,
	"circle-check": true,
	"info":         true,
	"map-pin":      true,
	"pin":          true,
	"calendar":     true,
	"star":         true,
}

// isKnownIconName reports whether raw is an exact lowercase icon identifier
// recognized by renderSafeIcon (so ListItem markers like "globe" or "check"
// render as icons while times, uppercase letters, numbers, and emojis stay text).
func isKnownIconName(raw string) bool {
	name := strings.TrimSpace(raw)
	if name == "" || name != strings.ToLower(name) {
		return false
	}
	if alias, ok := lucideToTablerAlias[name]; ok {
		name = alias
	}
	return embeddedTablerIcons[name] || vectorSafeIcons[name]
}

// renderSafeIcon renders an embedded Tabler SVG when available, or draws crisp
// 1.5px vector primitives for common icons ("minus", "circle", "check-circle",
// "info", "map-pin", "star", "calendar") without ever panicking.
func renderSafeIcon(rawName string, size float32, color s.Color) ui.Element {
	name := strings.TrimSpace(strings.ToLower(rawName))
	if alias, ok := lucideToTablerAlias[name]; ok {
		name = alias
	}
	if embeddedTablerIcons[name] {
		return widgets.Icon(name, size, color)
	}

	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := min(r.W, r.H) * 0.38
		sw := max(1.3, size*0.1)

		switch name {
		case "minus":
			pt.Line(cx-rad, cy, cx+rad, cy, sw, color)
		case "circle":
			p := &ui.Path{}
			p.Circle(cx, cy, rad)
			pt.StrokePath(p, sw, color)
		case "check-circle", "circle-check":
			p := &ui.Path{}
			p.Circle(cx, cy, rad*1.05)
			pt.StrokePath(p, sw, color)
			chk := &ui.Path{}
			chk.MoveTo(cx-rad*0.48, cy+rad*0.02)
			chk.LineTo(cx-rad*0.12, cy+rad*0.38)
			chk.LineTo(cx+rad*0.52, cy-rad*0.32)
			pt.StrokePath(chk, sw, color)
		case "info":
			p := &ui.Path{}
			p.Circle(cx, cy, rad*1.05)
			pt.StrokePath(p, sw, color)
			pt.Line(cx, cy-rad*0.05, cx, cy+rad*0.52, sw, color)
			dot := &ui.Path{}
			dot.Circle(cx, cy-rad*0.45, sw*0.7)
			pt.FillPath(dot, color)
		case "map-pin", "pin":
			p := &ui.Path{}
			p.Circle(cx, cy-rad*0.22, rad*0.62)
			pt.StrokePath(p, sw, color)
			pt.Line(cx-rad*0.45, cy+rad*0.05, cx, cy+rad*0.95, sw, color)
			pt.Line(cx+rad*0.45, cy+rad*0.05, cx, cy+rad*0.95, sw, color)
		case "calendar":
			box := ui.Rect{X: cx - rad, Y: cy - rad*0.8, W: rad * 2, H: rad * 1.75}
			pt.Border(box, color, sw, 2)
			pt.Line(box.X, box.Y+rad*0.5, box.X+box.W, box.Y+rad*0.5, sw, color)
		case "star":
			p := &ui.Path{}
			for i := 0; i < 10; i++ {
				ang := float64(i)*math.Pi/5 - math.Pi/2
				rr := rad
				if i%2 == 1 {
					rr = rad * 0.45
				}
				px := cx + float32(math.Cos(ang))*rr
				py := cy + float32(math.Sin(ang))*rr
				if i == 0 {
					p.MoveTo(px, py)
				} else {
					p.LineTo(px, py)
				}
			}
			p.Close()
			pt.StrokePath(p, sw, color)
		default:
			// Subtle geometric badge dot so unknown icon names stay clean and proportional.
			p := &ui.Path{}
			p.Circle(cx, cy, rad*0.55)
			pt.FillPath(p, color.Alpha(0.75))
		}
	})
}

func playSelectionHaptic(mobile bool) {
	if mobile && runtime.GOOS == "ios" {
		mygo.Haptics.Selection()
	}
}

func hairline(vertical bool) {
	if vertical {
		ui.Box().Style(s.Width(1), s.Height(s.Fill), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
			w := float32(1)
			if sc := pt.Scale(); sc > 1 {
				w = 1 / sc
			}
			pt.Fill(ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y, W: w, H: r.H}, s.Palette.Border, 0)
		})
		return
	}
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
		h := float32(1)
		if sc := pt.Scale(); sc > 1 {
			h = 1 / sc
		}
		pt.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-h)/2, W: r.W, H: h}, s.Palette.Border, 0)
	})
}
