package mobile

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/plugins/speech"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/prefs"
	"miya/internal/uiruntime"
	"miya/internal/voiceinput"
	"miya/internal/widgets"
)

const voiceAutoSendPreference = "phone-voice-auto-send"

type mobileVoiceSession interface {
	Results() <-chan speech.Result
	Stop()
	Cancel()
}

type mobileVoice struct {
	cancel                context.CancelFunc
	session               mobileVoiceSession
	owner, draft, partial string
	anchor, caret         int
	released              bool
	autoSend              bool
	final                 *speech.Result
}

// Touch arbitration, the hold threshold and pointer capture belong to MyGo's
// shared UI. Both phone platforms deliver the same events here.
func (m *App) voiceInput(ev ui.InputEvent) bool {
	// TODO(mygo 1.0): this ui.InputKind is gone: use OnPointer (ui.PointerEvent), OnPointerMove, OnKey (ui.KeyEvent), OnScroll, OnPinch and OnTouch
	switch ev.Kind {
	case ui.InputLongPress:
		m.beginVoice()
		return true
	case ui.InputPointerUp:
		if m.voice != nil {
			if ev.Canceled {
				m.cancelVoice()
			} else {
				m.endVoice()
			}
			return true
		}
	}
	return false
}

func (m *App) voiceOwner() string {
	return fmt.Sprintf("%s:%d:%s:%d:%s", m.Link, m.Generation, m.ComposerProject(), m.Open, m.composerAgent())
}

func (m *App) beginVoice() {
	if m.voice != nil || m.Sending || !m.voicePage() || m.Menu || m.ConversationMenu {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	v := &mobileVoice{cancel: cancel, owner: m.voiceOwner(), draft: m.Draft, autoSend: m.VoiceAutoSend}
	if doc := m.InlineInput.Doc; doc != nil {
		v.anchor, v.caret = doc.Selection()
	}
	m.voice = v
	m.SendErr = ""
	start := m.voiceStart
	dir := m.DataDir
	if start == nil {
		start = func(ctx context.Context) (mobileVoiceSession, error) { return voiceinput.Start(ctx, dir) }
	}
	// Capture starts on the touch's UI thread; the cloud runs in Session's
	// worker. MyGo permission prompts pump native events, so a release during
	// authorization can cancel ctx before the microphone is opened.
	session, err := start(ctx)
	if m.voice != v || ctx.Err() != nil {
		if session != nil {
			session.Cancel()
		}
		return
	}
	if err != nil {
		m.finishVoice(v, speech.Result{Err: err, Final: true})
		return
	}
	if session == nil {
		m.cancelVoice()
		return
	}
	v.session = session
	mobileFeedback(mygo.Haptics.Light)
	go func() {
		for r := range session.Results() {
			uiruntime.RunOnMain(func() {
				if m.voice != v {
					return
				}
				if r.Final {
					if v.released || r.Err != nil {
						m.finishVoice(v, r)
					} else {
						v.final = &r
						v.partial = r.Text
					}
				} else {
					v.partial = r.Text
				}
			})
		}
	}()
}

func (m *App) endVoice() {
	if v := m.voice; v != nil && !v.released {
		v.released = true
		if v.final != nil {
			m.finishVoice(v, *v.final)
			return
		}
		if v.session == nil {
			// A permission sheet may have consumed the release. Never begin
			// recording after the user's finger is already off the input.
			m.cancelVoice()
			return
		}
		v.session.Stop()
		mobileFeedback(mygo.Haptics.Light)
	}
}

func (m *App) cancelVoice() {
	if v := m.voice; v != nil {
		m.voice = nil
		v.cancel()
		if v.session != nil {
			v.session.Cancel()
		}
	}
}

func (m *App) finishVoice(v *mobileVoice, r speech.Result) {
	if m.voice != v {
		return
	}
	m.voice = nil
	v.cancel()
	if v.session != nil {
		v.session.Cancel()
	}
	if v.owner != m.voiceOwner() || !m.voicePage() {
		return
	}
	if r.Err != nil {
		m.SendErr = tr("Voice recognition failed. Check your network and microphone permission, then try again.")
		return
	}
	text := strings.TrimSpace(r.Text)
	if text == "" {
		m.SendErr = tr("No speech recognized. Press and hold to try again.")
		return
	}
	if m.Draft != v.draft {
		m.SendErr = tr("The draft changed during recording. Please try again.")
		return
	}
	if doc := m.InlineInput.Doc; doc != nil {
		doc.SetSelection(v.anchor, v.caret)
		m.Draft = m.InlineInput.InsertText(text)
	} else {
		m.Draft += text
	}
	mobileFeedback(mygo.Haptics.Success)
	if v.autoSend && v.released {
		m.Send()
	}
}

func (m *App) voicePage() bool {
	path := m.Router().Path()
	return m.Loaded && m.Link != "" && (path == "/" || path == "/thread")
}

// voiceStatus shows what is being recognized in a large card over the dimmed
// page, so the words can be read at a glance while the finger stays on the
// input. The touch stays captured by the input, so the overlay never takes
// the release.
//
// The overlay fades in as dictation starts, its card settling from a little
// smaller as a sheet does, and fades out with the last words once it ends.
func (m *App) voiceStatus() {
	c := ui.Current()
	target, fade := float32(0), ui.Animation{Duration: widgets.FadeOut}
	if m.voice != nil {
		m.voiceShown, target, fade = m.voice, 1, ui.Animation{Duration: widgets.FadeIn}
	}
	// Built with every composer, so that it rests hidden before a voice
	// starts and fades in from there.
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	shown := c.Root().AnimateTo("voice-overlay", target, fade)
	v := m.voiceShown
	if v == nil {
		return
	}
	if m.voice == nil && shown <= 0.001 {
		m.voiceShown = nil
		return
	}
	live := m.voice == v
	p := m.Pal
	label := tr("Listening… Release to finish")
	if v.autoSend {
		label = tr("Listening… Release to send")
	}
	if v.released {
		label = tr("Recognizing…")
		if v.autoSend {
			label = tr("Recognizing… Will send when ready")
		}
	}
	root := c.Root().Bounds()
	safe := safeAreaOf()
	scrim := s.RGBA(0, 0, 0, 0.35)
	if m.Dark {
		scrim = s.RGBA(0, 0, 0, 0.6)
	}
	ui.Overlay(func() {
		// TODO(mygo 1.0): .Width(root.W) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Height(root.H) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Padding(safe.Top + 24) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Opacity(max(0, min(shown, 1))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Key("voice-overlay").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(root.W), s.Height(root.H), s.Padding(safe.Top+24, safe.Right+24, safe.Bottom+24, safe.Left+24), s.Background(scrim), s.Opacity(max(0, min(shown, 1))), s.Align(s.Center), s.Justify(s.Center)).PassThrough(true).Children(func() {
			// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.sep) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
			card := ui.Column().Key("voice-card").Style(s.Width(s.Fill), s.MaxWidth(440), s.Padding(18, 20, 14, 20), s.Gap(14), s.Background(m.groupedSurface()), s.BorderWidth(0.5), s.BorderColor(p.sep), s.Radius(24), s.Shadow(s.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: 0, Color: s.RGBA(0, 0, 0, 0.28)}))
			widgets.EnterPose(card, s.Transform{Scale: 0.96, Y: 6}, widgets.SpringSheet)
			card.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					badge := p.link
					if v.released {
						badge = p.muted
					}
					// TODO(mygo 1.0): .Background(badge.Alpha(0.15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(14), s.Background(badge.Alpha(0.15)), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
						widgets.Icon("microphone", 16, badge)
					})
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(label).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Grow(1), s.MinWidth(0))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if !v.released {
						// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Spinner().Key("listening").Style(s.FontSize(m.Font(12)), s.TextColor(p.link))
					}
				})
				// The newest words stay in view: a long dictation overflows
				// upward and is clipped at the top.
				// TODO(mygo 1.0): .MinHeight(m.Font(22) * 1.5) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .MaxHeight(max(120, root.H*0.4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				body := ui.Column().Key("voice-text").Style(s.Width(s.Fill), s.MinHeight(m.Font(22)*1.5), s.MaxHeight(max(120, root.H*0.4)), s.Overflow(s.Clip), s.Justify(s.End))
				body.Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if v.partial != "" {
						// TODO(mygo 1.0): .FontSize(m.Font(22)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(v.partial).Style(s.FontSize(m.Font(22)), s.FontWeight(500), s.TextColor(p.ink), s.Width(s.Fill))
					} else {
						// TODO(mygo 1.0): .FontSize(m.Font(22)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("…").Style(s.FontSize(m.Font(22)), s.TextColor(p.muted))
					}
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if v.released {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
						// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
						m.phoneButton().Style(s.MinHeight(44)).Label(tr("Cancel voice input")).Disabled(!live).Children(func() {
							// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(p.link) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(tr("Cancel")).Style(s.FontSize(m.Font(15)), s.TextColor(p.link))
						}).OnClick(func() {
							m.cancelVoice()
						})
					})
				}
			})
		})
	})
}

func (m *App) voiceSettings() {
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup(tr("Voice input"), m.voicePermission, func() {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(12, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(tr("WeChat cloud recognition")).Style(s.FontSize(m.Font(17)), s.Grow(1), s.MinWidth(0))
			widgets.Icon("check", 18, m.Pal.link)
		})
		m.settingsSeparator()
		// TODO(mygo 1.0): settingsAction no longer takes a context: give the key to the element it makes with .Key
		m.settingsAction(tr("Allow microphone")).OnClick(func() {
			go func() {
				status, err := permissionflow.Request(context.Background(), permissionflow.Microphone)
				uiruntime.RunOnMain(func() {
					if err != nil || status != permissionflow.Granted {
						m.voicePermission = tr("Allow microphone access in system settings to use voice input.")
					} else {
						m.voicePermission = tr("Microphone access allowed")
					}
				})
			}()
		})
	})
	help := tr("Hold the input to speak. Release to insert the recognized text without sending.")
	if m.VoiceAutoSend {
		help = tr("Hold the input to speak. Release to recognize and send automatically.")
	}
	// TODO(mygo 1.0): settingsGroup no longer takes a context: give the key to the element it makes with .Key
	m.settingsGroup("", help, func() {
		if m.settingsSwitchRow("voice-auto-send", tr("Send when done speaking"), &m.VoiceAutoSend, tr("Enable sending after voice recognition"), false) {
			m.setVoiceAutoSend(m.VoiceAutoSend)
		}
	})
}

func (m *App) setVoiceAutoSend(enabled bool) {
	m.VoiceAutoSend = enabled
	value := "off"
	if enabled {
		value = "on"
	}
	prefs.Save(voiceAutoSendPreference, value)
}
