package controller

import (
	"crypto/sha256"
	"encoding/json"
	"sync"

	"miya/internal/remote"
)

// Receipts belong to this background service, not the connection carrying
// the request. A missing receipt (eviction or restart) is NOT a refusal.
const maxPhoneReceipts = 512

type phoneReceipt struct {
	digest [32]byte
	thread int
}

type phoneReceipts struct {
	mu      sync.Mutex
	entries map[string]phoneReceipt
	order   []string
}

// Hash attachments in place rather than encoding a second base64 copy.
// Image transfer IDs are ephemeral; only names and bytes identify the upload.
func phoneSendDigest(r remote.Request) [32]byte {
	images := r.Images
	r.Images = nil
	r.AckSeq, r.ResumeSeq, r.SessionID, r.StateDelta = 0, 0, "", false
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(r)
	for _, img := range images {
		_ = enc.Encode(img.Name)
		sum := sha256.Sum256(img.Data)
		h.Write(sum[:])
	}
	return [32]byte(h.Sum(nil))
}

func (b *phoneReceipts) lookup(id string) (phoneReceipt, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.entries[id]
	return v, ok
}

// Reserve before writing uploads. Zero means the owning connection has
// not confirmed admission. Never evict an in-flight request.
func (b *phoneReceipts) reserve(id string, digest [32]byte) (bool, remote.Frame) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f := remote.Frame{Type: "sent", RequestID: id}
	if prev, ok := b.entries[id]; ok {
		switch {
		case prev.digest != digest:
			f.Error = "This send ID was already used for another message."
		case prev.thread == 0:
			f.Error = "The previous message is still being sent"
		default:
			f.Thread = prev.thread
		}
		return false, f
	}
	if len(b.entries) >= maxPhoneReceipts {
		if len(b.order) == 0 {
			f.Error = "The previous message is still being sent"
			return false, f
		}
		delete(b.entries, b.order[0])
		b.order = b.order[1:]
	}
	if b.entries == nil {
		b.entries = make(map[string]phoneReceipt)
	}
	b.entries[id] = phoneReceipt{digest: digest}
	return true, f
}

func (b *phoneReceipts) finish(id string, thread int) {
	if id == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.entries[id]
	if !ok || v.thread != 0 {
		return
	}
	if thread == 0 {
		delete(b.entries, id)
		return
	}
	v.thread = thread
	b.entries[id] = v
	b.order = append(b.order, id)
}

func (ps *phoneSession) onSendReceipt(r remote.Request) bool {
	v, _ := ps.c.phoneReceipts.lookup(r.RequestID)
	return ps.send(remote.Frame{Type: "send-receipt", RequestID: r.RequestID, Thread: v.thread})
}
