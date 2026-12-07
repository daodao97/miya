//go:build miya_ios_input_test

package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/speech"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/uiruntime"
)

// Native input tests use the real phone page and composer, without a desktop
// connection or the ability to send a message. This entry is never shipped.
func MobileEntry() {
	m := NewMobileApp()
	m.Loaded, m.Link, m.Host = true, "miya://input-fixture", tr("Input test")
	source := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	thread := model.Thread{ID: 1, ServerID: "input-fixture", Agent: agentmeta.Default().ID, Title: tr("Native input interaction test"), HistoryLoaded: true}
	m.State = phoneproto.State{ReferenceSource: source, Projects: []model.ProjectSnapshot{{Name: "Miya", Path: "/input-fixture", Current: true, Threads: []model.Thread{thread}}}}
	m.OpenThread(thread)
	m.ShowThread(thread)
	if os.Getenv("MIYA_INPUT_AUTH_TEST") == "1" {
		a := interaction.Request{ID: json.RawMessage(`"input-authorization"`), ThreadID: thread.ServerID,
			Category: interaction.Form, Mode: "form",
			Message:         strings.Repeat("Complete the official sign-in and paste the authorization code.\n", 7),
			RequestedSchema: json.RawMessage(`{"type":"object","properties":{"code":{"type":"string","title":"Authorization code"}},"required":["code"]}`)}
		m.State.Approvals = []interaction.Request{a}
		m.approvalID = a.ID
		m.Router().Push("/approval")
	}
	m.Draft = os.Getenv("MIYA_INPUT_SAMPLE")
	if m.Draft == "" {
		m.Draft = "description"
	}
	if os.Getenv("MIYA_INPUT_VOICE_TEST") == "1" {
		// Test UIKit hold arbitration without microphone permissions or
		// uploading audio. The cloud path has a separate opt-in live test.
		m.voiceStart = newInputFixtureVoice
	}
	mygo.App.WhenReady(func() {
		m.win = mygo.NewWindow(mygo.WindowOptions{Title: tr("Miya Input Tests"), Width: 390, Height: 844, ExtendIntoSafeArea: true, Content: ui.View(func() {
			m.ViewRoot()
			// Expose editor commands in this test harness so native selection
			// and clipboard tests do not depend on an attached hardware keyboard.
			// This control is never part of the production composer.
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if m.InlineInput.EditMenu != nil {
				ui.ButtonBase().Key("test-edit").Style(style.Position(style.Absolute), style.Top(120), style.Right(12), style.MinHeight(44), style.Padding(8)).Label(tr("Edit text")).Children(func() {
					ui.Text(tr("Edit text"))
				}).PopoverMenuButton(m.InlineInput.EditMenu)
			}
		})})
		uiruntime.SetAppWindow(m.win)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

type inputFixtureVoice struct {
	results chan speech.Result
	stop    chan struct{}
	once    sync.Once
	cancel  context.CancelFunc
	started time.Time
}

func (s *inputFixtureVoice) Stop()                         { s.once.Do(func() { close(s.stop) }) }
func (s *inputFixtureVoice) Cancel()                       { s.cancel() }
func (s *inputFixtureVoice) Results() <-chan speech.Result { return s.results }
func newInputFixtureVoice(ctx context.Context) (mobileVoiceSession, error) {
	ctx, cancel := context.WithCancel(ctx)
	s := &inputFixtureVoice{results: make(chan speech.Result, 1), stop: make(chan struct{}), cancel: cancel, started: time.Now()}
	go func() {
		defer close(s.results)
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
		}
		if time.Since(s.started) < 250*time.Millisecond {
			s.results <- speech.Result{Err: errors.New("capture began after release"), Final: true}
			return
		}
		timer := time.NewTimer(300 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		select {
		case <-ctx.Done():
		case s.results <- speech.Result{Text: "voice transcription test", Final: true}:
		}
	}()
	return s, nil
}
