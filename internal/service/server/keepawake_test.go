package server

import (
	"sync/atomic"
	"testing"
)

func TestKeepAwakeLifecycle(t *testing.T) {
	var starts, stops atomic.Int32
	ka := &keepAwake{
		start: func() (func(), error) {
			starts.Add(1)
			return func() { stops.Add(1) }, nil
		},
	}

	ka.Set(false)
	if ka.Active() || starts.Load() != 0 {
		t.Fatal("idle Set(false) started assertion")
	}

	ka.Set(true)
	ka.Set(true) // idempotent
	if !ka.Active() || starts.Load() != 1 || stops.Load() != 0 {
		t.Fatalf("active=%v starts=%d stops=%d", ka.Active(), starts.Load(), stops.Load())
	}

	ka.Set(false)
	ka.Release() // idempotent
	if ka.Active() || starts.Load() != 1 || stops.Load() != 1 {
		t.Fatalf("after release: active=%v starts=%d stops=%d", ka.Active(), starts.Load(), stops.Load())
	}

	// Re-engaging after release starts a new assertion.
	ka.Set(true)
	if !ka.Active() || starts.Load() != 2 {
		t.Fatalf("re-engage failed: active=%v starts=%d", ka.Active(), starts.Load())
	}
	ka.Release()
	if ka.Active() || stops.Load() != 2 {
		t.Fatalf("second release failed: active=%v stops=%d", ka.Active(), stops.Load())
	}
}
