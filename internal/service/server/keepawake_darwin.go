//go:build darwin && !ios

package server

import (
	"os"
	"os/exec"
	"strconv"
	"sync"
)

// startKeepAwake spawns `caffeinate -i -w <pid>` to prevent macOS idle sleep
// without blocking lid-closed battery sleep; `-w <pid>` guarantees caffeinate
// exits automatically if the Miya service crashes.
func startKeepAwake() (func(), error) {
	cmd := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-done
		})
	}, nil
}
