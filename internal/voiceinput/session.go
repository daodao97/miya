package voiceinput

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/audiocapture"
	"github.com/egoist/mygo/plugins/speech"
)

// ProviderName is the speech (plugins/speech) provider that recognizes speech through
// WeChat's cloud service.
const ProviderName = "wechat"

// Provider captures with plugins/audiocapture and streams the audio to the cloud.
// Dir keeps the service's device identity.
type Provider struct{ Dir string }

var register struct {
	once sync.Once
	err  error
}

// Start begins a WeChat recognition session, registering the provider on
// first use; dir is fixed by the first call.
func Start(ctx context.Context, dir string) (*speech.Session, error) {
	register.once.Do(func() { register.err = speech.RegisterProvider(ProviderName, Provider{Dir: dir}) })
	if register.err != nil {
		return nil, register.err
	}
	return speech.Start(ctx, speech.Options{Provider: ProviderName})
}

func (p Provider) Start(ctx context.Context, _ speech.Options, emit func(speech.Result)) (speech.Recording, error) {
	// speech.Start ends capture after its MaxDuration; this bounds the cloud
	// round trips that follow.
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	r := &recording{audio: make(chan []byte, 640), cancel: cancel}
	mic, err := audiocapture.Open(audiocapture.Options{
		Format:     audiocapture.PresetSpeech,
		BuiltInMic: true,
	})
	if err != nil {
		cancel()
		return nil, err
	}
	r.mic = mic
	stop := context.AfterFunc(ctx, mic.RequestStop)
	if err := mic.Start(); err != nil {
		stop()
		_ = mic.Close()
		cancel()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		stop()
		mic.RequestStop()
		_ = mic.Close()
		cancel()
		return nil, err
	}
	go r.capture(ctx)
	go func() {
		defer cancel()
		defer mic.RequestStop()
		defer stop()
		text, err := recognizeWechat(ctx, p.Dir, r.audio, func(text string) { emit(speech.Result{Text: text}) })
		if captureError := r.captureErr(); captureError != nil {
			err = captureError
		}
		emit(speech.Result{Text: text, Final: true, Err: err})
	}()
	return r, nil
}

// recording hands microphone audio to the recognizer. Stop ends capture and
// waits for the cloud's final text; Cancel discards the recording at once.
type recording struct {
	mu           sync.Mutex
	audio        chan []byte
	captureError error
	mic          *audiocapture.Recorder
	cancel       context.CancelFunc
	stopOnce     sync.Once
}

func (r *recording) Stop() {
	r.stopOnce.Do(func() {
		r.mic.RequestStop()
		// Also bound finalization when release precedes the cloud handshake.
		time.AfterFunc(20*time.Second, r.cancel)
	})
}

func (r *recording) Cancel() { r.cancel(); r.mic.RequestStop() }

func (r *recording) captureErr() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.captureError
}

// capture drains 16 kHz mono PCM through the last frame after RequestStop.
// Each buffer belongs to the recognizer once queued.
func (r *recording) capture(ctx context.Context) {
	defer close(r.audio)
	defer r.mic.Close()
	for {
		pcm := make([]byte, 3200)
		n, err := r.mic.ReadPCM16(ctx, pcm)
		if n > 0 {
			select {
			case r.audio <- pcm[:n]:
			default:
				err = errors.New("voice audio buffer full")
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				r.mu.Lock()
				r.captureError = err
				r.mu.Unlock()
			}
			return
		}
	}
}
