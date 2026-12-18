package control

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"miya/internal/desktop"
)

type virtualSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (c *Client) CreateVirtualDisplay(ctx context.Context, width, height int) (desktop.Display, error) {
	var display desktop.Display
	data, err := c.do(ctx, http.MethodPost, "/virtual-display", virtualSize{width, height})
	if err == nil {
		err = json.Unmarshal(data, &display)
	}
	return display, err
}

// Creation is explicit and idempotent for the lifetime of one ordinary
// desktop lease. It never selects a display or authorizes input on its own.
func (d *Server) serveVirtualDisplay(w http.ResponseWriter, r *http.Request, l *desktopLease) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var size virtualSize
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&size) != nil || dec.Decode(new(any)) != io.EOF || min(size.Width, size.Height) < 480 || min(size.Width, size.Height) > 900 || max(size.Width, size.Height) > 1920 {
		http.Error(w, "Invalid display size", 400)
		return
	}
	// Creating a display and enabling the privacy overlay both change
	// the display set seen by the helper. Never start them concurrently.
	if !d.privacyWork.TryLock() {
		http.Error(w, "Privacy mode is changing. Try again shortly.", 429)
		return
	}
	defer d.privacyWork.Unlock()
	if !d.work.TryLock() {
		http.Error(w, "The desktop is busy. Try again later.", 429)
		return
	}
	defer d.work.Unlock()
	d.mu.Lock()
	if d.valid(l.token) != l || !l.pick {
		d.mu.Unlock()
		http.Error(w, "Display selection is not available in this view", 403)
		return
	}
	if !d.displaysAvailable() || d.CreateVirtualDisplay == nil {
		d.mu.Unlock()
		http.Error(w, "Virtual display unavailable", 501)
		return
	}
	if l.virtual.ID != 0 {
		existing := l.virtual
		sameSize := (existing.Width == 2*size.Width && existing.Height == 2*size.Height) ||
			(existing.Width == size.Width && existing.Height == size.Height)
		if sameSize || d.ResizeVirtualDisplay == nil {
			d.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(existing)
			return
		}
		if l.unlocking || l.launching || l.actionPending || d.privacyState(l).Enabled {
			d.mu.Unlock()
			http.Error(w, "The desktop is busy. Try again later.", 409)
			return
		}
		virtualID := existing.ID
		d.mu.Unlock()
		if d.Locked != nil {
			locked, err := d.Locked()
			if err != nil || locked {
				http.Error(w, "Unlock your Mac first", 423)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		defer context.AfterFunc(l.ctx, cancel)()
		resized, err := d.ResizeVirtualDisplay(ctx, virtualID, size.Width, size.Height)
		d.mu.Lock()
		if d.valid(l.token) != l || ctx.Err() != nil || err != nil || resized.ID != virtualID || resized.UUID == "" || d.privacyState(l).Enabled {
			d.mu.Unlock()
			http.Error(w, "Unable to resize virtual display", 503)
			return
		}
		resized.Virtual = true
		l.virtual = resized
		if l.display != nil && sameDesktopDisplay(l.display, &resized) {
			cp := resized
			l.display = &cp
		}
		d.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resized)
		return
	}
	if l.unlocking || l.launching || l.actionPending || d.privacyState(l).Enabled {
		d.mu.Unlock()
		http.Error(w, "The desktop is busy. Try again later.", 409)
		return
	}
	d.mu.Unlock()
	if d.Locked != nil {
		locked, err := d.Locked()
		if err != nil || locked {
			http.Error(w, "Unlock your Mac first", 423)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	defer context.AfterFunc(l.ctx, cancel)()
	display, release, err := d.CreateVirtualDisplay(ctx, size.Width, size.Height)
	d.mu.Lock()
	if d.valid(l.token) != l || ctx.Err() != nil || err != nil || release == nil || display.ID == 0 || display.UUID == "" || display.Main || d.privacyState(l).Enabled {
		d.mu.Unlock()
		if release != nil {
			release()
		}
		http.Error(w, "Unable to create a virtual display", 503)
		return
	}
	display.Virtual = true
	l.virtual, l.releaseVirtual = display, release
	d.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(display)
}
