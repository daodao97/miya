package control

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"miya/internal/desktop"
)

func TestVirtualDisplayLifecycle(t *testing.T) {
	d, token, displays, _ := displayTestDesktop(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c := testDesktopClient(t, d, token)
	if _, err := c.CreateVirtualDisplay(ctx, 600, 1200); Status(err) != 501 {
		t.Fatal(err)
	}
	created, released := new(atomic.Int32), new(atomic.Int32)
	v := desktop.Display{ID: 8, UUID: "temp", Width: 1200, Height: 2400}
	d.CreateVirtualDisplay = func(context.Context, int, int) (desktop.Display, func(), error) {
		created.Add(1)
		return v, func() { released.Add(1) }, nil
	}
	// CoreGraphics may only know the logical bounds of the new screen.
	logical := v
	logical.Width, logical.Height = v.Width/2, v.Height/2
	d.Displays = func() ([]desktop.Display, error) { return append(displays, logical), nil }
	if s, err := c.Session(ctx); err != nil || !s.VirtualDisplay {
		t.Fatal(s, err)
	}
	for _, size := range [][2]int{{1, 600}, {480, 1921}, {1000, 1000}} {
		if _, err := c.CreateVirtualDisplay(ctx, size[0], size[1]); Status(err) != 400 {
			t.Fatal(err)
		}
	}
	for range 2 {
		if display, err := c.CreateVirtualDisplay(ctx, 600, 1200); err != nil || !display.Virtual || display.ID != v.ID {
			t.Fatal(display, err)
		}
	}
	if created.Load() != 1 {
		t.Fatal("duplicate display")
	}
	if ds, err := c.Displays(ctx); err != nil || len(ds) != 3 || !ds[2].Virtual || ds[2].Width != v.Width || ds[0].Virtual {
		t.Fatal(ds, err)
	}
	if _, _, err := c.Frame(ctx); Status(err) != 403 {
		t.Fatal("unexpected grant", err)
	}
	if selected, err := c.SelectDisplay(ctx, v); err != nil || !selected.Virtual || selected.Height != v.Height {
		t.Fatal(selected, err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	active := d.valid(token).display
	d.mu.Unlock()
	if active == nil || !active.Virtual || active.Width != v.Width || active.Height != v.Height {
		t.Fatal("start lost the virtual display backing size")
	}
	c.Stop()
	d.Revoke(token)
	for released.Load() == 0 && Wait(ctx, 5*time.Millisecond) {
	}
	if released.Load() != 1 {
		t.Fatal("display was not released exactly once")
	}
}

func TestVirtualDisplayDeniedForWindowLease(t *testing.T) {
	d, token, _ := mockDesktop(t)
	c := testDesktopClient(t, d, token)
	if _, err := c.CreateVirtualDisplay(context.Background(), 480, 980); Status(err) != 403 {
		t.Fatal(err)
	}
}

func TestVirtualDisplayCancelledDuringCreation(t *testing.T) {
	d, token, _, _ := displayTestDesktop(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	entered, released := make(chan struct{}), make(chan struct{})
	d.CreateVirtualDisplay = func(ctx context.Context, w, h int) (desktop.Display, func(), error) {
		close(entered)
		<-ctx.Done()
		return desktop.Display{ID: 15, UUID: "disconnected"}, func() { close(released) }, nil
	}
	c := testDesktopClient(t, d, token)
	result := make(chan error, 1)
	go func() { _, err := c.CreateVirtualDisplay(ctx, 640, 1200); result <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("not started")
	}
	d.Revoke(token)
	select {
	case <-released:
	case <-ctx.Done():
		t.Fatal("orphaned display")
	}
	if err := <-result; err == nil {
		t.Fatal("accepted display after revocation")
	}
}
