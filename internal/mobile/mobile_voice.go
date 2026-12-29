package mobile

import (
	"context"
	"fmt"
	"strings"
	"time"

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
	cancel        context.CancelFunc
	session       mobileVoiceSession
	owner, draft  string
	desktopToken  string
	partial       *ui.Signal[string]
	anchor, caret int
	released      bool
	autoSend      bool
	final         *speech.Result
}

// Keep the press through the hold so the same gesture can stop or cancel
// capture, even when the finger lifts outside the composer.
func (m *App) bindVoice(el ui.Element, canHold func() bool, tap func()) {
	c := ui.Current()
	var stopTimer func()
	var start ui.Point
	held, moved := false, false
	stopWaiting := func() {
		if stopTimer != nil {
			stopTimer()
			stopTimer = nil
		}
	}
	cancel := func() {
		stopWaiting()
		if held {
			held = false
			m.cancelVoice()
		}
	}
	el.KeepFocus().TouchPointer().OnClick(func() {
		if tap != nil && !moved && m.voice == nil {
			tap()
		}
	})
	el.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			cancel()
			moved = false
			if ev.Button == 0 && canHold() && m.voice == nil {
				start = ev.Window
				stopTimer = c.After(500*time.Millisecond, func() {
					stopTimer = nil
					if !canHold() || m.voice != nil {
						return
					}
					held, moved = true, true
					m.beginVoice()
				})
			}
		case ui.PointerMove:
			dx, dy := ev.Window.X-start.X, ev.Window.Y-start.Y
			if stopTimer != nil && dx*dx+dy*dy > 64 {
				stopWaiting()
				moved = true
			}
		case ui.PointerRelease:
			stopWaiting()
			if held {
				held = false
				m.endVoice()
			}
		case ui.PointerCancel:
			cancel()
		}
	})
	ui.OnCleanup(cancel)
}

func (m *App) voiceOwner() string {
	if m.desktopVoicePage() {
		return fmt.Sprintf("desktop:%s:%d:%s", m.Link, m.Generation, m.DesktopPage.Client.Token())
	}
	return fmt.Sprintf("%s:%d:%s:%d:%s", m.Link, m.Generation, m.ComposerProject(), m.Open, m.composerAgent())
}

func (m *App) beginVoice() {
	defer m.Refresh()
	onDesktop := m.desktopVoicePage()
	if m.voice != nil || !m.voicePage() || m.Menu || m.ConversationMenu {
		return
	}
	if onDesktop {
		if m.DesktopPage.Voice.Sending {
			return
		}
	} else if m.Sending {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	v := &mobileVoice{cancel: cancel, owner: m.voiceOwner(), draft: m.Draft, autoSend: m.VoiceAutoSend, partial: ui.NewSignal("")}
	if onDesktop {
		v.desktopToken = m.DesktopPage.Client.Token()
		v.autoSend = true
		m.DesktopPage.Voice.Hint = ""
		m.DesktopPage.More, m.DesktopPage.appSwitcher = false, false
	} else {
		if doc := m.InlineInput.Doc; doc != nil {
			v.anchor, v.caret = doc.Selection()
		}
		m.SendErr = ""
	}
	m.voice = v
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
		gotFinal := false
		for r := range session.Results() {
			if r.Final {
				gotFinal = true
			}
			r := r
			uiruntime.RunOnMain(func() {
				if m.voice != v {
					return
				}
				if r.Final {
					if v.released || r.Err != nil {
						m.finishVoice(v, r)
						return
					}
					v.final = &r
				}
				v.partial.Set(r.Text)
			})
		}
		if !gotFinal {
			uiruntime.RunOnMain(func() {
				if m.voice == v {
					m.finishVoice(v, speech.Result{Final: true})
				}
			})
		}
	}()
}

func (m *App) endVoice() {
	defer m.Refresh()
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
	defer m.Refresh()
	if v := m.voice; v != nil {
		m.voice = nil
		v.cancel()
		if v.session != nil {
			v.session.Cancel()
		}
	}
}

func (m *App) finishVoice(v *mobileVoice, r speech.Result) {
	defer m.Refresh()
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
	if v.desktopToken != "" {
		p := m.DesktopPage
		if p == nil || p.Client.Token() != v.desktopToken {
			return
		}
		if r.Err != nil {
			p.Voice.Hint = ""
			p.Voice.DismissedError = ""
			p.Voice.State.Error = tr("Voice recognition failed. Check your network and microphone permission, then try again.")
			return
		}
		text := strings.TrimSpace(r.Text)
		if text == "" {
			m.showDesktopVoiceHint(p, tr("No speech recognized. Press and hold to try again."))
			return
		}
		mobileFeedback(mygo.Haptics.Success)
		m.SendDesktopVoice(p, text)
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
	if m.desktopVoicePage() {
		return true
	}
	path := m.Router().Path()
	return m.Loaded && m.Link != "" && (path == "/" || path == "/thread")
}

// Keep one overlay per recording. Partial results update its text in place
// without restarting the scrim and card's entrance animations.
func (m *App) voiceOverlay() {
	ui.DynamicOn(func() *mobileVoice {
		m.revision().Get()
		return m.voice
	}, func(v *mobileVoice) {
		if v != nil {
			m.voiceStatus(v)
		}
	})
}

func (m *App) voiceStatus(v *mobileVoice) {
	c := ui.Current()
	p := m.Pal
	released := ui.NewMemo(func() bool {
		m.revision().Get()
		return v.released
	})
	label := func() string {
		if released.Get() {
			if v.desktopToken != "" {
				return tr("Recognizing…")
			}
			if v.autoSend {
				return tr("Recognizing… Will send when ready")
			}
			return tr("Recognizing…")
		}
		if v.desktopToken != "" {
			return tr("Listening… Release to run")
		}
		if v.autoSend {
			return tr("Listening… Release to send")
		}
		return tr("Listening… Release to finish")
	}
	partial := func() string {
		text := v.partial.Get()
		if text == "" {
			return "…"
		}
		return text
	}
	badge := func() s.Color {
		if released.Get() {
			return p.muted
		}
		return p.link
	}
	window, insets := c.Size(), c.SafeArea()
	scrim := s.RGBA(0, 0, 0, 0.35)
	if m.Dark {
		scrim = s.RGBA(0, 0, 0, 0.6)
	}
	ui.Overlay(func() {
		ui.Column().Key("voice-overlay").Style(s.Position(s.Absolute), s.Left(0), s.Top(0),
			s.Width(func() float32 { return window.Get().Width }), s.Height(func() float32 { return window.Get().Height }),
			s.Dynamic(func() s.Attr {
				safe := insets.Get()
				return s.Padding(safe.Top+24, safe.Right+24, safe.Bottom+24, safe.Left+24)
			}), s.Background(scrim), widgets.CrossFade, s.Align(s.Center), s.Justify(s.Center)).PassThrough(true).Children(func() {
			card := ui.Column().Key("voice-card").Style(s.Width(s.Fill), s.MaxWidth(440), s.Padding(18, 20, 14, 20), s.Gap(14),
				s.Background(m.groupedSurface()), s.BorderWidth(0.5), s.BorderColor(p.sep), s.Radius(24),
				s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.28)})).
				IgnoreInput(func() bool { return !released.Get() })
			widgets.EnterPose(card, s.Transform{Scale: 0.96, Y: 6}, widgets.SpringSheet)
			card.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Width(28), s.Height(28), s.NoShrink(true), s.Radius(14),
						s.Background(func() s.Color { return badge().Alpha(0.15) }), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
						ui.DynamicOn(badge, func(color s.Color) { widgets.Icon("microphone", 16, color) })
					})
					ui.Text(label).Style(s.FontSize(m.Font(13)), s.TextColor(p.muted), s.Grow(1), s.MinWidth(0))
					ui.Show(func() bool { return !released.Get() }, func() {
						ui.Spinner().Key("listening").Style(s.FontSize(m.Font(12)), s.TextColor(p.link))
					})
				})
				// Long dictation overflows upward so the newest words stay visible.
				ui.Column().Key("voice-text").Style(s.Width(s.Fill), s.MinHeight(m.Font(22)*1.5),
					s.MaxHeight(func() float32 { return max(120, window.Get().Height*0.4) }), s.Overflow(s.Clip), s.Justify(s.End)).Children(func() {
					ui.Text(partial).Style(s.FontSize(m.Font(22)), s.FontWeight(500), s.Width(s.Fill), s.TextColor(func() s.Color {
						if v.partial.Get() == "" {
							return p.muted
						}
						return p.ink
					}))
				})
				ui.Show(released, func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
						m.phoneButton().Style(s.MinHeight(44)).Label(tr("Cancel voice input")).Children(func() {
							ui.Text(tr("Cancel")).Style(s.FontSize(m.Font(15)), s.TextColor(widgets.LinkInk))
						}).OnClick(m.cancelVoice)
					})
				})
			})
		})
	})
}

func (m *App) voiceSettings() {
	m.settingsGroup(tr("Voice input"), m.voicePermission, func() {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(52), s.Padding(12, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Text(tr("WeChat cloud recognition")).Style(s.FontSize(m.Font(17)), s.Grow(1), s.MinWidth(0))
			widgets.Icon("check", 18, m.Pal.link)
		})
		m.settingsSeparator()
		m.settingsAction(tr("Allow microphone")).OnClick(func() {
			defer m.Refresh()
			go func() {
				status, err := permissionflow.Request(context.Background(), permissionflow.Microphone)
				uiruntime.RunOnMain(func() {
					if err != nil || status != permissionflow.Granted {
						m.voicePermission = tr("Allow microphone access in system settings to use voice input.")
					} else {
						m.voicePermission = tr("Microphone access allowed")
					}
					m.Refresh()
				})
			}()
		})
	})
	help := tr("Hold the input to speak. Release to insert the recognized text without sending.")
	if m.VoiceAutoSend {
		help = tr("Hold the input to speak. Release to recognize and send automatically.")
	}
	m.settingsGroup("", help, func() {
		m.settingsSwitchRow("voice-auto-send", tr("Send when done speaking"), &m.VoiceAutoSend, tr("Enable sending after voice recognition"), false, func() {
			m.setVoiceAutoSend(m.VoiceAutoSend)
		})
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
