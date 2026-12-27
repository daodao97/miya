package server

import (
	"log"
	"sync"
)

// keepAwake holds a single OS idle-sleep prevention assertion (macOS
// caffeinate -i -w <pid>) while the service is busy or has a scheduled task
// due soon, releasing it immediately once everything is idle.
type keepAwake struct {
	mu    sync.Mutex
	stop  func()
	start func() (func(), error)
}

func newKeepAwake() *keepAwake {
	return &keepAwake{start: startKeepAwake}
}

func (k *keepAwake) Set(needed bool) {
	if k == nil || k.start == nil {
		return
	}
	k.mu.Lock()
	if needed {
		if k.stop != nil {
			k.mu.Unlock()
			return
		}
		stopFn, err := k.start()
		if err != nil {
			k.mu.Unlock()
			log.Printf("miya: keep-awake failed: %v", err)
			return
		}
		k.stop = stopFn
		k.mu.Unlock()
		return
	}
	stopFn := k.stop
	k.stop = nil
	k.mu.Unlock()
	if stopFn != nil {
		stopFn()
	}
}

func (k *keepAwake) Release() { k.Set(false) }

func (k *keepAwake) Active() bool {
	if k == nil {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.stop != nil
}
