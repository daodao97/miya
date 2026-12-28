package view

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"miya/internal/chat/presentation"
	"miya/internal/translate"
	"miya/internal/widgets"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// translation is the state of one reply's translation into one language.
type translation struct {
	// id names it in the link of its button; key where the agents run
	// (translate.Key).
	id      int
	key     string
	content string
	target  translate.Target
	text    string
	err     string
	pending bool
	// elsewhere says another window or phone is having it translated.
	elsewhere bool
	// shown says the translation, not the original, is on screen.
	shown bool
	// autoAsked says automatic translation asked for it once: going back
	// to the original, or failing, does not ask again by itself.
	autoAsked bool
	// lookedAt is the TranslationRevision, plus one, at which the view last
	// asked whether another device translated it.
	lookedAt uint64
}

// maxAutoTranslations is how many replies translate by themselves at once:
// a history full of replies to translate asks for a few at a time.
const maxAutoTranslations = 2

// translateScheme starts the destination of a reply's translate button: a
// link at the end of its last line, which the button's icon draws.
const translateScheme = "miya-translate:"

// translationFade is how a reply crosses to its translation and back. It
// is its own, not one of widgets' motions: a whole reply changes language
// in place, so the new text comes in through a longer blur than SwapFade's
// small label, and the old goes at once rather than fade under it, as
// CrossFade's would, where two texts of other lengths would overlap.
var translationFade = style.Of(
	style.Enter(style.Opacity(0), style.Blur(3), style.Y(4)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 320 * time.Millisecond, Ease: ui.EaseOut},
		Opacity:   true,
		Pose:      true,
		Shadow:    true,
	}),
)

func (app *View) translatable() bool {
	return app.Translate != nil && widgets.TranslationEnabled() && (app.CanTranslate == nil || app.CanTranslate())
}

// translationFor returns the state of content's translation into target,
// made on first use.
func (app *View) translationFor(content string, target translate.Target) *translation {
	k := target.Tag + "\x00" + content
	if s := app.translations[k]; s != nil {
		return s
	}
	if app.translations == nil {
		app.translations, app.translationIDs = map[string]*translation{}, map[int]*translation{}
	}
	app.translationSerial++
	s := &translation{id: app.translationSerial, key: translate.Key(content, target.Tag), content: content, target: target}
	app.translations[k], app.translationIDs[s.id] = s, s
	return s
}

// withTranslateButton ends src with the button of s, on its last line
// where that is text; after a table, code block or image, the button goes
// on its own line so the previous block keeps its original rendering.
func withTranslateButton(src string, s *translation, label string) string {
	src = strings.TrimRight(src, " \t\n")
	last := src[strings.LastIndexByte(src, '\n')+1:]
	trimmed := strings.TrimSpace(last)
	sep := " "
	if strings.HasPrefix(trimmed, "![") || strings.HasPrefix(trimmed, "|") || strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") ||
		strings.HasPrefix(last, "    ") || strings.HasPrefix(last, "\t") || presentation.HasTrailingCitationDirective(src) {
		sep = "\n\n"
	}
	return src + sep + "[](" + translateScheme + strconv.Itoa(s.id) + ` "` + strings.ReplaceAll(label, `"`, `'`) + `")`
}

// hookTranslateLinks makes the view's links to translateScheme draw the
// translate button and toggle their reply, leaving others to the host's
// LinkIcon and OnLink. Hosts set Md before the first frame.
func (app *View) hookTranslateLinks() {
	if app.translateHooked {
		return
	}
	app.translateHooked = true
	icon, open, color := app.Md.LinkIcon, app.Md.OnLink, app.Md.LinkColor
	app.Md.LinkColor = func(dest string) (markdown.Color, bool) {
		if strings.HasPrefix(dest, translateScheme) {
			// Next to invisible: the link has no text, and the line a link
			// shows under it on hover would underline the icon.
			return style.RGBA(0, 0, 0, 1.0/255.0), true
		}
		if color != nil {
			return color(dest)
		}
		return markdown.Color{}, false
	}
	app.Md.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
		if s, ok := app.translateLink(dest); ok {
			return app.translateIcon(s, size), true
		}
		if icon != nil {
			return icon(dest, size)
		}
		return markdown.InlineObject{}, false
	}
	app.Md.OnLink = func(dest string) bool {
		if s, ok := app.translateLink(dest); ok {
			app.toggleTranslation(s)
			return true
		}
		return open == nil || open(dest)
	}
}

func (app *View) translateLink(dest string) (*translation, bool) {
	rest, ok := strings.CutPrefix(dest, translateScheme)
	if !ok {
		return nil, false
	}
	id, err := strconv.Atoi(rest)
	if err != nil {
		return nil, false
	}
	s := app.translationIDs[id]
	return s, s != nil
}

// translateIcon draws the button of s: its icon after the last word, muted,
// in the accent color while the translation shows, pulsing while the agent
// translates.
func (app *View) translateIcon(s *translation, size float32) markdown.InlineObject {
	side := size * 0.95
	gap := size * 0.3
	return markdown.InlineObject{
		Width: gap + side, Height: side * 0.82, Depth: side * 0.18,
		Draw: func(p *ui.Painter, r ui.Rect) {
			color := widgets.Muted
			switch {
			case s.pending || s.elsewhere:
				p.AnimationFrameRate(20)
				t := float64(p.Now().UnixMilli()%1200) / 1200
				color = color.Alpha(float32(0.35 + 0.65*(0.5+0.5*math.Cos(2*math.Pi*t))))
			case s.shown && s.text != "":
				// Lighter once it did its work: the translation reads on its own.
				color = color.Alpha(0.55)
			}
			p.Icon(widgets.IconSVG("language"), ui.Rect{X: r.X + gap, Y: r.Y + (r.H-side)/2, W: side, H: side}, color)
		},
	}
}

// toggleTranslation answers a click on the button of s: show the
// translation, asking for it the first time, or the original again.
func (app *View) toggleTranslation(s *translation) {
	switch {
	case s.pending:
	case s.shown:
		s.shown = false
		app.bumpTranslate()
	case s.text != "":
		s.shown, s.err = true, ""
		app.bumpTranslate()
	default:
		app.startTranslation(s, nil)
	}
}

// startTranslation asks the agent for s, then shows it; done, if set, runs
// as the answer comes.
func (app *View) startTranslation(s *translation, done func()) {
	s.pending, s.err = true, ""
	app.bumpTranslate()
	app.Translate(app.C.ViewThread(), s.content, s.target.Tag, func(text string, err error) {
		s.pending = false
		if done != nil {
			done()
		}
		if err != nil {
			s.err = err.Error()
			app.bumpTranslate()
			return
		}
		s.text, s.shown = text, true
		app.bumpTranslate()
	})
}

// lookupTranslation shows the translation of s another device made, as
// the count of translations where the agents run changes: one translated
// on the desktop shows translated on the phone, and the other way round.
func (app *View) lookupTranslation(s *translation) {
	if app.LookupTranslations == nil || app.TranslationRevision == nil || s.text != "" || s.pending {
		return
	}
	at := app.TranslationRevision() + 1
	if s.lookedAt == at {
		return
	}
	key := s.key
	// A phone without its desktop asks again once it has it.
	if app.LookupTranslations([]string{key}, func(found map[string]string) {
		if text, ok := found[key]; ok && s.text == "" && !s.pending {
			s.text, s.shown, s.err = text, true, ""
			app.bumpTranslate()
		}
	}) {
		s.lookedAt = at
	}
}

// autoTranslate translates a reply that shows, once, when the device asks
// for it, a few at a time: the others wait for the next frame after one is
// done.
func (app *View) autoTranslate(s *translation) {
	if s.autoAsked || s.pending || s.text != "" || app.autoTranslating >= maxAutoTranslations {
		return
	}
	s.autoAsked = true
	app.autoTranslating++
	app.startTranslation(s, func() { app.autoTranslating-- })
}

// assistantText shows a reply. A finished one in another language than the
// device translates into ends with a button, on its last line, that
// switches it to that language and back. The original stays mounted while
// the reply grows and when the translation button appears on completion.
func (app *View) assistantText(key any, source func() string, done func() bool, rows *ListHandle) {
	c := ui.Current()
	content := ui.NewMemo(func() string { return stripImagePlaceholders(source()) })
	state := ui.NewMemo(func() *translation {
		if !done() || !app.translatable() {
			return nil
		}
		if target := widgets.TranslationTarget(); translate.Needed(content.Get(), target.Tag) {
			app.hookTranslateLinks()
			return app.translationFor(content.Get(), target)
		}
		return nil
	})
	pendingFn := func() bool {
		_ = app.sigTranslateRev().Get()
		st := state.Get()
		if st == nil {
			return false
		}
		st.elsewhere = st.text == "" && !st.pending && app.TranslatingElsewhere != nil && app.TranslatingElsewhere(st.key)
		return st.pending || st.elsewhere
	}
	type translationRequest struct {
		state    *translation
		revision uint64
		auto     bool
	}
	ui.Watch(func() translationRequest {
		if st := state.Get(); st != nil {
			_ = app.sigTranslateRev().Get()
			auto := widgets.Translation().Auto && app.autoTranslating < maxAutoTranslations && !st.autoAsked && !st.pending && st.text == ""
			r := translationRequest{state: st, auto: auto}
			if app.TranslationRevision != nil {
				_ = app.C.ViewRevision()
				r.revision = app.TranslationRevision()
			}
			return r
		}
		return translationRequest{}
	}, func(r, _ translationRequest) {
		if r.state == nil {
			return
		}
		ui.OnCleanup(c.After(0, func() {
			if state.Peek() == r.state {
				app.lookupTranslation(r.state)
				if r.auto {
					app.autoTranslate(r.state)
				}
			}
		}))
	})
	original := func() string {
		src := presentation.FormatCitations(content.Get(), !done())
		if st := state.Get(); st != nil {
			label := fmt.Sprintf(tr("Translate to %s"), i18n.Autonym(st.target.Tag))
			return withTranslateButton(src, st, label)
		}
		return src
	}
	showingTranslation := func() bool {
		_ = app.sigTranslateRev().Get()
		st := state.Get()
		return st != nil && st.shown && st.text != ""
	}
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(2)).Children(func() {
		body := ui.Column().Style(style.Width(style.Fill), style.MinWidth(0))
		translatingShimmer(body, pendingFn)
		body.Children(func() {
			ui.Show(showingTranslation, func() {
				ui.Column().Key("translation").Style(style.Width(style.Fill), style.MinWidth(0), translationFade).Children(func() {
					markdown.View(func() string {
						_ = app.sigTranslateRev().Get()
						if st := state.Get(); st != nil {
							return withTranslateButton(presentation.FormatCitations(st.text, false), st, tr("Show original"))
						}
						return ""
					}, app.findMarkdown(key, app.assistantMarkdown()))
				})
			}, func() {
				originalBody := ui.Column().Key("original").Style(style.Width(style.Fill), style.MinWidth(0))
				if st := state.Peek(); st != nil && st.text != "" {
					originalBody.Style(translationFade)
				}
				originalBody.Children(func() {
					reply := markdown.Stream(original, done, app.findMarkdown(key, app.assistantMarkdown()))
					if rows != nil {
						ui.Effect(func() {
							if reply.Selecting() {
								// Keep the text under the pointer as new text grows the row.
								_ = original()
								_ = done()
								rows.HoldPlace()
							}
						})
					}
				})
			})
		})
		ui.Dynamic(func() {
			_ = app.sigTranslateRev().Get()
			if st := state.Get(); st != nil && st.err != "" {
				widgets.MutedText(tr(st.err)).Key("translate-error").Style(style.FontSize(12), style.MinWidth(0), style.Wrap(true))
			}
		})
	})
}

// translatingShimmer shows that the agent is translating the text of body:
// it dims, and a band of light sweeps across it, word after word, until
// the translation comes. Without motion it only dims.
func translatingShimmer(body ui.Element, pending func() bool) {
	c := ui.Current()
	dim := ui.AnimateTo(func() float32 {
		if pending() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: widgets.FadeIn, Ease: ui.EaseOut})
	const low = 0.32
	body.Style(ui.LiveOpacity(func() float32 {
		d := dim.Get()
		if d <= 0 {
			return 1
		}
		if !c.Preferences().ReduceMotion && pending() {
			// Mask controls opacity during shimmer sweep.
			return 1
		}
		return 1 - (1-low)*d
	}))
	ui.Show(func() bool {
		return pending() && !c.Preferences().ReduceMotion
	}, func() {
		loop := ui.Loop(1600*time.Millisecond, ui.Linear)
		const half = 0.22
		black := style.RGB(0, 0, 0)
		clamp := func(x float32) float32 { return min(max(x, 0), 1) }
		ui.Effect(func() {
			d := dim.Get()
			base := 1 - (1-low)*d
			at := -half + (1+2*half)*loop.Get()
			stops := []ui.GradientStop{
				{Color: black.Alpha(base), At: 0},
				{Color: black.Alpha(base), At: clamp(at - half)},
				{Color: black, At: clamp(at)},
				{Color: black.Alpha(base), At: clamp(at + half)},
				{Color: black.Alpha(base), At: 1},
			}
			body.Mask(ui.Mask{Image: ui.LinearGradient{Angle: 90, Stops: stops}})
		})
		ui.OnCleanup(func() { body.Mask() })
	})
}
