package control

import (
	"bytes"
	"context"
	"testing"
	"time"

	"miya/internal/desktop"
)

func TestCaptureLeaseSnapshotAndOnRevoke(t *testing.T) {
	revoked := make(chan string, 1)
	img := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	srv := &Server{
		OnRevoke: func(token string) { revoked <- token },
		Native: Native{
			CaptureFrame: func(ctx context.Context, disp *desktop.Display, win *desktop.Window, opts desktop.FrameOptions) ([]byte, error) {
				if opts.MaxEdge != InteractiveFrameMaxEdge || opts.Quality != 85 {
					t.Errorf("unexpected frame options: %+v", opts)
				}
				return img, nil
			},
		},
	}

	token, err := srv.Open(context.Background())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	srv.AllowPick(token)

	snap, err := srv.CaptureLeaseSnapshot(context.Background(), token)
	if err != nil {
		t.Fatalf("CaptureLeaseSnapshot: %v", err)
	}
	if !bytes.Equal(snap.Image, img) || snap.WindowOnly || snap.Locked {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	srv.Revoke(token)
	select {
	case got := <-revoked:
		if got != token {
			t.Fatalf("OnRevoke token = %q, want %q", got, token)
		}
	case <-time.After(time.Second):
		t.Fatal("OnRevoke did not fire")
	}

	if _, err := srv.CaptureLeaseSnapshot(context.Background(), token); Status(err) != 410 {
		t.Fatalf("revoked capture err = %v, want 410", err)
	}
}

func TestCaptureLeaseSnapshotReportsLockedScreen(t *testing.T) {
	srv := &Server{
		Native: Native{
			Capture: func() ([]byte, error) { return []byte("img"), nil },
			Locked:  func() (bool, error) { return true, nil },
		},
	}
	token, err := srv.Open(context.Background())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	srv.AllowPick(token)
	snap, err := srv.CaptureLeaseSnapshot(context.Background(), token)
	if Status(err) != 423 || !snap.Locked {
		t.Fatalf("locked snapshot got snap=%+v err=%v, want 423 locked", snap, err)
	}
}
