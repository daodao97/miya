package widgets

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/bot"
)

type botAvatarPalette struct {
	lightFill string
	darkFill  string
	lightEye  string
	darkEye   string
}

var botAvatarColors = map[string]botAvatarPalette{
	"ink":     {lightFill: "#1C1C1E", darkFill: "#F2F2F7", lightEye: "#FFFFFF", darkEye: "#1C1C1E"},
	"blue":    {lightFill: "#2A92FE", darkFill: "#3B9EFF", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
	"cyan":    {lightFill: "#14B8A6", darkFill: "#2DD4BF", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
	"green":   {lightFill: "#00BD6B", darkFill: "#1FD183", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
	"yellow":  {lightFill: "#F5A623", darkFill: "#FFB83D", lightEye: "#FFFFFF", darkEye: "#1C1C1E"},
	"orange":  {lightFill: "#FF781C", darkFill: "#FF8533", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
	"red":     {lightFill: "#FF3E51", darkFill: "#FF5263", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
	"magenta": {lightFill: "#F04E9E", darkFill: "#FF66B3", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
	"violet":  {lightFill: "#9B72F8", darkFill: "#A985FF", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
	"brown":   {lightFill: "#A27952", darkFill: "#B88E66", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
	"gray":    {lightFill: "#8E8E93", darkFill: "#98989D", lightEye: "#FFFFFF", darkEye: "#FFFFFF"},
}

type botShapeSpec struct {
	body  string // SVG elements using %s placeholder for fill color
	eyeY  float64
	eyeDX float64
	eyeW  float64
	eyeH  float64
}

var botAvatarShapes = map[string]botShapeSpec{
	"blob": {
		body:  `<circle cx="32" cy="32" r="26" fill="%s"/>`,
		eyeY:  29.5,
		eyeDX: 7.4,
		eyeW:  5.4,
		eyeH:  12.4,
	},
	"squircle": {
		body:  `<path d="M32 6 C50.5 6 58 13.5 58 32 C58 50.5 50.5 58 32 58 C13.5 58 6 50.5 6 32 C6 13.5 13.5 6 32 6 Z" fill="%s"/>`,
		eyeY:  29.5,
		eyeDX: 7.6,
		eyeW:  5.4,
		eyeH:  12.4,
	},
	"cloud": {
		body: `<path d="M18 52 C10.2 52 5 46.5 5 39.2 C5 33 8.8 28 14.4 26.5 C15.8 18.2 22.8 12 31.6 12 C40.8 12 48.2 18.5 49.4 27.1 C55 28.4 59 33.3 59 39.4 C59 46.5 53.6 52 46 52 Z" fill="%s"/>`,
		eyeY:  34.0,
		eyeDX: 7.2,
		eyeW:  5.0,
		eyeH:  11.4,
	},
	"clover": {
		body:  `<g fill="%s"><circle cx="21.5" cy="21.5" r="14.5"/><circle cx="42.5" cy="21.5" r="14.5"/><circle cx="21.5" cy="42.5" r="14.5"/><circle cx="42.5" cy="42.5" r="14.5"/><rect x="18" y="18" width="28" height="28"/></g>`,
		eyeY:  31.5,
		eyeDX: 7.2,
		eyeW:  5.0,
		eyeH:  11.6,
	},
	"flower": {
		body:  `<g fill="%s"><circle cx="32" cy="17.5" r="11.5"/><circle cx="44.6" cy="24.8" r="11.5"/><circle cx="44.6" cy="39.2" r="11.5"/><circle cx="32" cy="46.5" r="11.5"/><circle cx="19.4" cy="39.2" r="11.5"/><circle cx="19.4" cy="24.8" r="11.5"/><circle cx="32" cy="32" r="15"/></g>`,
		eyeY:  31.5,
		eyeDX: 6.4,
		eyeW:  4.6,
		eyeH:  10.8,
	},
	"star": {
		body:  `<path d="M32 6 C35.2 6 37.8 11.4 40.5 13.4 C43.2 15.4 49.5 14.5 52 17 C54.5 19.5 53.5 25.7 54.8 28.6 C56.1 31.5 59.5 36.2 58 39.5 C56.5 42.8 50.6 44 48.4 46.8 C46.2 49.6 46.5 55.6 43.2 57.2 C39.9 58.8 35.2 55.2 32 55.2 C28.8 55.2 24.1 58.8 20.8 57.2 C17.5 55.6 17.8 49.6 15.6 46.8 C13.4 44 7.5 42.8 6 39.5 C4.5 36.2 7.9 31.5 9.2 28.6 C10.5 25.7 9.5 19.5 12 17 C14.5 14.5 20.8 15.4 23.5 13.4 C26.2 11.4 28.8 6 32 6 Z" fill="%s"/>`,
		eyeY:  32.0,
		eyeDX: 6.6,
		eyeW:  4.6,
		eyeH:  10.8,
	},
	"sparkle": {
		body:  `<path d="M32 5 C36.2 5 39.2 18.2 42.5 21.5 C45.8 24.8 59 27.8 59 32 C59 36.2 45.8 39.2 42.5 42.5 C39.2 45.8 36.2 59 32 59 C27.8 59 24.8 45.8 21.5 42.5 C18.2 39.2 5 36.2 5 32 C5 27.8 18.2 24.8 21.5 21.5 C24.8 18.2 27.8 5 32 5 Z" fill="%s"/>`,
		eyeY:  32.0,
		eyeDX: 5.8,
		eyeW:  4.2,
		eyeH:  10.0,
	},
	"heart": {
		body:  `<path d="M32 56.5 C29.5 56.5 8 43.5 8 25.2 C8 15.2 15.4 9 23.8 9 C28.1 9 30.8 11.2 32 13.4 C33.2 11.2 35.9 9 40.2 9 C48.6 9 56 15.2 56 25.2 C56 43.5 34.5 56.5 32 56.5 Z" fill="%s"/>`,
		eyeY:  29.0,
		eyeDX: 6.8,
		eyeW:  4.8,
		eyeH:  10.8,
	},
	"pebble": {
		body:  `<path d="M34 8 C47.5 8 58 17.5 58 31.5 C58 46.5 46.5 56.5 30.5 56.5 C15.5 56.5 6 47.5 6 33.5 C6 19.5 18.5 8 34 8 Z" fill="%s"/>`,
		eyeY:  30.5,
		eyeDX: 7.4,
		eyeW:  5.2,
		eyeH:  12.0,
	},
	"bean": {
		body:  `<path d="M23 9 C34 5.5 48 11.5 53.5 23.5 C58.8 35 55.5 50 43.5 55 C32.5 59.5 18 54 12.5 42.5 C9.2 35.5 11.5 29.5 10.2 23.2 C8.8 16.5 14 11.8 23 9 Z" fill="%s"/>`,
		eyeY:  31.0,
		eyeDX: 6.8,
		eyeW:  4.8,
		eyeH:  11.4,
	},
	"capsule": {
		body:  `<rect x="13" y="5" width="38" height="54" rx="19" fill="%s"/>`,
		eyeY:  27.5,
		eyeDX: 6.4,
		eyeW:  4.8,
		eyeH:  11.4,
	},
	"hex": {
		body:  `<path d="M26.5 7.2 Q32 4 37.5 7.2 L52.5 15.8 Q58 19 58 25.4 L58 38.6 Q58 45 52.5 48.2 L37.5 56.8 Q32 60 26.5 56.8 L11.5 48.2 Q6 45 6 38.6 L6 25.4 Q6 19 11.5 15.8 Z" fill="%s"/>`,
		eyeY:  30.5,
		eyeDX: 7.4,
		eyeW:  5.2,
		eyeH:  12.0,
	},
	"gem": {
		body:  `<path d="M21 9 L43 9 Q47.2 9 49.6 12.4 L57 22.8 Q59.5 26.4 57 30 L36.6 55.4 Q32 61 27.4 55.4 L7 30 Q4.5 26.4 7 22.8 L14.4 12.4 Q16.8 9 21 9 Z" fill="%s"/>`,
		eyeY:  28.5,
		eyeDX: 7.0,
		eyeW:  4.8,
		eyeH:  11.2,
	},
	"shield": {
		body:  `<path d="M32 6 C41.5 6 49.5 8.5 53.5 11.5 Q56 13.4 56 17 L56 30.5 C56 44.5 44.5 54 34.8 57.6 Q32 58.6 29.2 57.6 C19.5 54 8 44.5 8 30.5 L8 17 Q8 13.4 10.5 11.5 C14.5 8.5 22.5 6 32 6 Z" fill="%s"/>`,
		eyeY:  28.5,
		eyeDX: 7.0,
		eyeW:  5.0,
		eyeH:  11.6,
	},
	"teardrop": {
		body:  `<path d="M32 6 C35.5 6 55 25.5 55 38.5 C55 50.4 44.8 58 32 58 C19.2 58 9 50.4 9 38.5 C9 25.5 28.5 6 32 6 Z" fill="%s"/>`,
		eyeY:  37.5,
		eyeDX: 6.8,
		eyeW:  4.8,
		eyeH:  11.2,
	},
	"house": {
		body:  `<path d="M28.2 8.2 Q32 5 35.8 8.2 L55 24.4 Q58 27 58 31 L58 48 Q58 56 50 56 L14 56 Q6 56 6 48 L6 31 Q6 27 9 24.4 Z" fill="%s"/>`,
		eyeY:  36.5,
		eyeDX: 7.2,
		eyeW:  5.0,
		eyeH:  11.4,
	},
}

type botAvatarLayerSVGs struct {
	body       *ui.SVG
	eyes       *ui.SVG
	happyEyes  *ui.SVG
	eyeCenterY float32
}

var (
	// Playful mascot springs — livelier than standard UI controls, still crisp.
	botMascotSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.34}}
	botGazeSpring   = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0.14}}
	botBlinkAnim    = ui.Animation{Duration: 95 * time.Millisecond, Ease: ui.EaseInOut}
)

var botAvatarSVGCache sync.Map // shape -> botAvatarLayerSVGs

func botAvatarLayers(shape string) botAvatarLayerSVGs {
	spec, ok := botAvatarShapes[shape]
	if !ok {
		shape = "blob"
		spec = botAvatarShapes[shape]
	}
	if v, ok := botAvatarSVGCache.Load(shape); ok {
		return v.(botAvatarLayerSVGs)
	}
	bodySVG := ui.MustParseSVG([]byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64">%s</svg>`,
		fmt.Sprintf(spec.body, "currentColor"),
	)))
	lx := 32.0 - spec.eyeDX - spec.eyeW/2
	rx := 32.0 + spec.eyeDX - spec.eyeW/2
	ey := spec.eyeY - spec.eyeH/2
	er := spec.eyeW / 2
	eyesSVG := ui.MustParseSVG([]byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="%.2f" fill="currentColor"/><rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="%.2f" fill="currentColor"/></svg>`,
		lx, ey, spec.eyeW, spec.eyeH, er,
		rx, ey, spec.eyeW, spec.eyeH, er,
	)))
	// Joyful upturned ^ ^ smiling arcs matching each shape's eye coordinates.
	arcHalfW := spec.eyeW * 0.72
	arcStroke := spec.eyeW * 0.56
	arcBaseY := spec.eyeY + spec.eyeH*0.12
	arcPeakY := spec.eyeY - spec.eyeH*0.42
	lcx := 32.0 - spec.eyeDX
	rcx := 32.0 + spec.eyeDX
	happySVG := ui.MustParseSVG([]byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><path d="M%.2f %.2f Q%.2f %.2f %.2f %.2f M%.2f %.2f Q%.2f %.2f %.2f %.2f" fill="none" stroke="currentColor" stroke-width="%.2f" stroke-linecap="round"/></svg>`,
		lcx-arcHalfW, arcBaseY, lcx, arcPeakY, lcx+arcHalfW, arcBaseY,
		rcx-arcHalfW, arcBaseY, rcx, arcPeakY, rcx+arcHalfW, arcBaseY,
		arcStroke,
	)))
	layers := botAvatarLayerSVGs{
		body:       bodySVG,
		eyes:       eyesSVG,
		happyEyes:  happySVG,
		eyeCenterY: float32(spec.eyeY / 64.0),
	}
	botAvatarSVGCache.Store(shape, layers)
	return layers
}

// BotAvatarColor returns the adaptive swatch color for an avatar color key.
func BotAvatarColor(colorKey string) style.Color {
	pal, ok := botAvatarColors[colorKey]
	if !ok {
		pal = botAvatarColors["blue"]
	}
	return style.LightDark(style.Hex(pal.lightFill), style.Hex(pal.darkFill))
}

func botAvatarEyeColor(colorKey string) style.Color {
	pal, ok := botAvatarColors[colorKey]
	if !ok {
		pal = botAvatarColors["blue"]
	}
	return style.LightDark(style.Hex(pal.lightEye), style.Hex(pal.darkEye))
}

// BotAvatarIcon renders a geometric mascot avatar with explicit shape & color,
// adapting automatically to Light and Dark appearance via style.LightDark and
// responding with a playful spring micro-bounce on hover and press.
func BotAvatarIcon(shape, colorKey string, size float32) {
	botAvatarIconStyled(shape, colorKey, size, false)
}

func botAvatarIconStyled(shape, colorKey string, size float32, happy bool) {
	layers := botAvatarLayers(shape)
	bodyColor := BotAvatarColor(colorKey)
	eyeColor := botAvatarEyeColor(colorKey)
	eyeSVG := layers.eyes
	if happy {
		eyeSVG = layers.happyEyes
	}
	ui.Box().Style(
		style.Width(size),
		style.Height(size),
		style.NoShrink(true),
		style.Hover(style.Scale(1.10), style.Rotate(-5)),
		style.Pressed(style.Scale(0.92)),
		ui.Animate(&ui.Transition{Animation: botMascotSpring, Pose: true}),
	).Children(func() {
		ui.Icon(layers.body).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.FontSize(size), style.TextColor(bodyColor))
		ui.Icon(eyeSVG).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.FontSize(size), style.TextColor(eyeColor))
	})
}

// BotAvatarHero renders an alive interactive hero mascot (used on the Bot
// Welcome screen and the Avatar Picker stage) with:
//   - bouncy entrance pop + friendly welcome blink
//   - smooth spring 3D body tilt & parallax eye-gaze tracking toward the cursor
//   - click/tap to pet: squish-and-hop spring jump + happy ^ ^ smiling eyes
//   - sparse natural eye blink while mounted (0% CPU between blinks, paint-only LivePose)
func BotAvatarHero(shape, colorKey string, size float32, lookX, lookY ui.Reader[float32], happyOnMount bool) {
	layers := botAvatarLayers(shape)
	bodyColor := BotAvatarColor(colorKey)
	eyeColor := botAvatarEyeColor(colorKey)

	ctx := ui.Current()
	// Body spring channels
	scaleX := ui.NewAnimated(float32(0.86), botMascotSpring)
	scaleY := ui.NewAnimated(float32(0.86), botMascotSpring)
	hopY := ui.NewAnimated(float32(3), botMascotSpring)
	tilt := ui.NewAnimated(float32(-5), botMascotSpring)
	rotX := ui.NewAnimated(float32(0), botGazeSpring)
	rotY := ui.NewAnimated(float32(0), botGazeSpring)
	// Eye spring channels
	gazeX := ui.NewAnimated(float32(0), botGazeSpring)
	gazeY := ui.NewAnimated(float32(0), botGazeSpring)
	eyeScaleY := ui.NewAnimated(float32(1), botBlinkAnim)
	happy := ui.NewSignal(happyOnMount)

	// Settle from playful entrance pose immediately.
	scaleX.Set(1)
	scaleY.Set(1)
	hopY.Set(0)
	tilt.Set(0)

	// Fixed timer cancel slots so long-lived views never accumulate closures
	// and rapid re-triggers cancel stale pending callbacks cleanly.
	var (
		blinkLoopCancel func()
		blinkOpenCancel func()
		petHopCancel    func()
		petSettleCancel func()
		happyEndCancel  func()
	)
	cancelSlot := func(slot *func()) {
		if *slot != nil {
			(*slot)()
			*slot = nil
		}
	}
	replaceTimer := func(slot *func(), d time.Duration, fn func()) {
		cancelSlot(slot)
		*slot = ctx.After(d, func() {
			*slot = nil
			fn()
		})
	}
	ui.OnCleanup(func() {
		cancelSlot(&blinkLoopCancel)
		cancelSlot(&blinkOpenCancel)
		cancelSlot(&petHopCancel)
		cancelSlot(&petSettleCancel)
		cancelSlot(&happyEndCancel)
	})

	if happyOnMount {
		replaceTimer(&happyEndCancel, 520*time.Millisecond, func() { happy.Set(false) })
	}

	triggerBlink := func() {
		if happy.Peek() {
			return
		}
		eyeScaleY.Set(0.10)
		replaceTimer(&blinkOpenCancel, 105*time.Millisecond, func() {
			eyeScaleY.Set(1)
		})
	}

	// Friendly welcome blink after entrance, then sparse natural blink every ~4.6s.
	var loopBlink func()
	loopBlink = func() {
		triggerBlink()
		replaceTimer(&blinkLoopCancel, 4600*time.Millisecond, loopBlink)
	}
	replaceTimer(&blinkLoopCancel, 650*time.Millisecond, loopBlink)

	applyGaze := func(nx, ny float32) {
		nx = clampF32(nx, -1, 1)
		ny = clampF32(ny, -1, 1)
		gazeX.Set(nx * size * 0.075)
		gazeY.Set(ny * size * 0.055)
		rotY.Set(nx * 14)
		rotX.Set(-ny * 10)
		if !happy.Peek() {
			tilt.Set(nx * 4.5)
		}
	}

	triggerPet := func() {
		happy.Set(true)
		eyeScaleY.Set(1)
		cancelSlot(&blinkOpenCancel)
		// Squish down briefly, then spring hop up and settle.
		scaleX.Set(1.16)
		scaleY.Set(0.84)
		hopY.Set(size * 0.05)
		tilt.Set(8)
		replaceTimer(&petHopCancel, 95*time.Millisecond, func() {
			scaleX.Set(0.94)
			scaleY.Set(1.09)
			hopY.Set(-size * 0.11)
			tilt.Set(-5)
		})
		replaceTimer(&petSettleCancel, 230*time.Millisecond, func() {
			scaleX.Set(1)
			scaleY.Set(1)
			hopY.Set(0)
			tilt.Set(0)
		})
		replaceTimer(&happyEndCancel, 620*time.Millisecond, func() {
			happy.Set(false)
		})
	}

	// Track external normalized gaze (e.g. pointer moving anywhere in Welcome view or Picker).
	if lookX != nil && lookY != nil {
		ui.Effect(func() {
			applyGaze(lookX.Get(), lookY.Get())
		})
	}

	heroBounds := ui.Rect{W: size, H: size}
	hit := ui.ButtonBase().Key(fmt.Sprintf("hero-mascot:%s:%s", shape, colorKey)).Label(shape).Style(
		style.Width(size),
		style.Height(size),
		style.NoShrink(true),
		style.Cursor(style.CursorPointer),
	)
	hit.Draw(func(_ *ui.Painter, r ui.Rect) {
		heroBounds = r
	})
	hit.OnHover(func(over bool) {
		if over {
			if !happy.Peek() {
				scaleX.Set(1.06)
				scaleY.Set(1.06)
				hopY.Set(-size * 0.04)
			}
		} else {
			if !happy.Peek() {
				scaleX.Set(1)
				scaleY.Set(1)
				hopY.Set(0)
			}
			if lookX == nil {
				applyGaze(0, 0)
			}
		}
	})
	if lookX == nil {
		hit.OnPointerMove(func(x, y float32) {
			w, h := heroBounds.W, heroBounds.H
			if w <= 0 {
				w = size
			}
			if h <= 0 {
				h = size
			}
			cx := heroBounds.X + w/2
			cy := heroBounds.Y + h/2
			applyGaze((x-cx)/(w/2), (y-cy)/(h/2))
		})
	}
	hit.OnClick(triggerPet)
	hit.Children(func() {
		ui.Box().Style(
			style.Width(size),
			style.Height(size),
			ui.LivePose(func() style.Transform {
				return style.Transform{
					Y:           hopY.Get(),
					Rotate:      tilt.Get(),
					RotateX:     rotX.Get(),
					RotateY:     rotY.Get(),
					Perspective: 320,
					ScaleX:      scaleX.Get(),
					ScaleY:      scaleY.Get(),
				}
			}),
		).Children(func() {
			ui.Icon(layers.body).Style(
				style.Position(style.Absolute),
				style.Left(0),
				style.Top(0),
				style.FontSize(size),
				style.TextColor(bodyColor),
			)
			ui.Box().Style(
				style.Position(style.Absolute),
				style.Left(0),
				style.Top(0),
				style.Width(size),
				style.Height(size),
				ui.LivePose(func() style.Transform {
					return style.Transform{
						OriginX: style.Frac(0.5),
						OriginY: style.Frac(layers.eyeCenterY),
						X:       gazeX.Get(),
						Y:       gazeY.Get(),
						ScaleY:  eyeScaleY.Get(),
					}
				}),
			).Children(func() {
				ui.Show(happy.Get, func() {
					ui.Icon(layers.happyEyes).Style(
						style.Position(style.Absolute),
						style.Left(0),
						style.Top(0),
						style.FontSize(size),
						style.TextColor(eyeColor),
					)
				}, func() {
					ui.Icon(layers.eyes).Style(
						style.Position(style.Absolute),
						style.Left(0),
						style.Top(0),
						style.FontSize(size),
						style.TextColor(eyeColor),
					)
				})
			})
		})
	})
}

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// BotAvatarBySpec renders a bot's resolved avatar (geometric mascot by default,
// or circular initials / group badge when appropriate).
func BotAvatarBySpec(avatar, seed, name string, group, builtin bool, size float32, bg, fg style.Color) {
	if group && strings.TrimSpace(avatar) == "" {
		BotAvatarInitials(name, true, size, bg, fg)
		return
	}
	spec, useMascot := bot.ParseAvatar(avatar, seed, builtin)
	if !useMascot {
		BotAvatarInitials(name, group, size, bg, fg)
		return
	}
	BotAvatarIcon(spec.Shape, spec.Color, size)
}
