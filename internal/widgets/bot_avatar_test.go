package widgets

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/bot"
)

func TestBotAvatarShapesRenderAndSnapshot(t *testing.T) {
	dir := os.Getenv("MIYA_AVATAR_PREVIEW_DIR")
	colors := []string{"blue", "green", "orange", "red", "violet", "cyan", "magenta", "yellow", "ink", "brown", "blue", "green", "orange", "violet", "cyan", "red"}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		ApplyDesktopPalette(dark)
		tt := ui.NewTester(func() {
			bg := style.Hex("#F7F8FA")
			cardBg := style.Hex("#FFFFFF")
			ink := style.Hex("#1C1C1E")
			muted := style.Hex("#6E6E73")
			if dark {
				bg = style.Hex("#121214")
				cardBg = style.Hex("#1C1C1E")
				ink = style.Hex("#F2F2F7")
				muted = style.Hex("#8E8E93")
			}
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(bg), style.Padding(24), style.Gap(20)).Children(func() {
				ui.Text("Built-in Bot Avatars ("+mode+")").Style(style.FontSize(18), style.FontWeight(600), style.TextColor(ink))
				// 16 shapes in 4 rows x 4 cols
				for r := 0; r < 4; r++ {
					ui.Row().Style(style.Gap(16)).Children(func() {
						for c := 0; c < 4; c++ {
							idx := r*4 + c
							sh := bot.AvatarShapes[idx]
							col := colors[idx%len(colors)]
							ui.Column().Style(style.Width(136), style.Padding(14), style.Radius(14), style.Background(cardBg), style.Align(style.Center), style.Gap(8)).Children(func() {
								BotAvatarIcon(sh, col, 56)
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									BotAvatarIcon(sh, col, 22)
									ui.Text(sh).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(muted))
								})
							})
						}
					})
				}
				// 11 color swatches row
				ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(8, 0, 0, 0)).Children(func() {
					for _, ck := range bot.AvatarColors {
						ui.Column().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
							BotAvatarIcon("blob", ck, 34)
							ui.Text(ck).Style(style.FontSize(10), style.TextColor(muted))
						})
					}
				})
			})
		}, 640, 700)
		tt.SetDark(dark)
		tt.Frame()
		if dir != "" {
			_ = os.MkdirAll(dir, 0o755)
			f, err := os.Create(filepath.Join(dir, "geometric-avatars-"+mode+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				f.Close()
				t.Fatal(err)
			}
			f.Close()
		}
		tt.Close()
	}
}

func TestBotAvatarHeroAnimationsAndHappyEyes(t *testing.T) {
	dir := os.Getenv("MIYA_AVATAR_PREVIEW_DIR")

	// 1. Verify interactive lifecycle: entrance settles (0% idle CPU), gaze moves,
	// click-to-pet animates & shows happy eyes, and blink loop keeps timer count bounded.
	ApplyDesktopPalette(false)
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Hex("#FFFFFF"))).Children(func() {
			BotAvatarHero("blob", "blue", 72, nil, nil, false)
		})
	}, 220, 220)
	defer tt.Close()

	tt.Frame()
	if !tt.Animating() {
		t.Fatalf("expected entrance spring animation to be active on initial mount")
	}
	// Advance past entrance spring + initial welcome blink so avatar is completely at rest.
	tt.Advance(1400 * time.Millisecond)
	if tt.Animating() {
		t.Fatalf("expected hero mascot to settle to 0%% idle animation between blinks")
	}
	restingPix := append([]byte(nil), tt.Image().Pix...)

	// Pointer move inside hero should trigger gaze + 3D tilt animation.
	tt.MoveTo(ui.Point{X: 138, Y: 92})
	tt.Frame()
	if !tt.Animating() {
		t.Fatalf("expected pointer gaze to trigger smooth spring animation")
	}
	tt.Advance(450 * time.Millisecond)
	gazingPix := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(restingPix, gazingPix) {
		t.Fatalf("expected pointer gaze to visibly move eyes / tilt mascot")
	}

	// Click/pet should trigger squish-hop + happy ^ ^ eyes.
	if err := tt.Click("blob"); err != nil {
		t.Fatalf("click hero mascot: %v", err)
	}
	tt.Advance(110 * time.Millisecond)
	happyPix := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(restingPix, happyPix) || bytes.Equal(gazingPix, happyPix) {
		t.Fatalf("expected click-to-pet to visibly animate squish-hop and happy eyes")
	}

	// Advance through several blink intervals and verify timers stay strictly bounded.
	for i := 0; i < 4; i++ {
		tt.Advance(4700 * time.Millisecond)
	}
	if n := tt.Timers(); n > 3 {
		t.Fatalf("expected bounded timer count across blink cycles, got %d", n)
	}

	// 2. Render Light & Dark snapshot of happy ^ ^ eyes + live BotAvatarPicker.
	if dir != "" {
		sampleShapes := []struct{ shape, color string }{
			{"blob", "blue"},
			{"squircle", "green"},
			{"cloud", "cyan"},
			{"clover", "violet"},
			{"star", "orange"},
			{"heart", "red"},
			{"shield", "ink"},
			{"teardrop", "yellow"},
		}
		for _, dark := range []bool{false, true} {
			mode := "light"
			if dark {
				mode = "dark"
			}
			ApplyDesktopPalette(dark)
			selected := "blob:blue"
			snap := ui.NewTester(func() {
				bg := style.Hex("#F7F8FA")
				cardBg := style.Hex("#FFFFFF")
				ink := style.Hex("#1C1C1E")
				muted := style.Hex("#6E6E73")
				if dark {
					bg = style.Hex("#121214")
					cardBg = style.Hex("#1C1C1E")
					ink = style.Hex("#F2F2F7")
					muted = style.Hex("#8E8E93")
				}
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(bg), style.Padding(24), style.Gap(20)).Children(func() {
					ui.Text("Bot Avatar Expressions & Picker ("+mode+")").Style(style.FontSize(17), style.FontWeight(600), style.TextColor(ink))
					// Neutral vs Happy ^ ^ eyes
					ui.Row().Style(style.Gap(12), style.Wrap(true)).Children(func() {
						for _, item := range sampleShapes {
							ui.Column().Style(style.Width(134), style.Padding(12), style.Radius(12), style.Background(cardBg), style.Align(style.Center), style.Gap(8)).Children(func() {
								ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
									botAvatarIconStyled(item.shape, item.color, 44, false)
									botAvatarIconStyled(item.shape, item.color, 44, true)
								})
								ui.Text(item.shape).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(muted))
							})
						}
					})
					// Live BotAvatarPicker card
					ui.Box().Style(style.Width(580), style.Padding(16), style.Radius(14), style.Background(cardBg)).Children(func() {
						BotAvatarPicker(selected, "Miya", "Miya", false, true, false, false, func(av string) {
							selected = av
						})
					})
				})
			}, 640, 620)
			snap.SetDark(dark)
			snap.Advance(1400 * time.Millisecond)
			_ = os.MkdirAll(dir, 0o755)
			f, err := os.Create(filepath.Join(dir, "avatar-animations-picker-"+mode+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, snap.Image()); err != nil {
				f.Close()
				t.Fatal(err)
			}
			f.Close()
			snap.Close()
		}
	}
}
