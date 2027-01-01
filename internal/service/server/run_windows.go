//go:build windows

package server

import (
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"miya/internal/appdir"
	"miya/internal/async"
	svcproto "miya/internal/service/protocol"
)

func Run(factory func(*async.Executor) *Service, cleanup func()) error {
	dir := appdir.Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := lockServiceFile(filepath.Join(dir, "service.lock"))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)

	sock := svcproto.Socket()
	if sockDir := filepath.Dir(sock); filepath.Clean(sockDir) != filepath.Clean(dir) {
		if err := os.MkdirAll(sockDir, 0o700); err != nil {
			return err
		}
	}
	os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer ln.Close()

	ex := async.NewExecutor()
	var s *Service
	ready := make(chan struct{})
	ex.Push(func() { s = factory(ex); close(ready) })
	go func() {
		<-ready
		go s.Serve(ln)
		go s.PublishLoop()
		go s.watchIdle(15 * time.Second)
		log.Printf("miya: service on %s (pid %d)", sock, os.Getpid())
	}()

	quit := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		<-ready
		select {
		case <-s.Quit:
		case <-signals:
			ex.Push(s.Stop)
			<-s.Quit
		}
		close(quit)
	}()

	ex.Loop(quit)
	ln.Close()
	os.Remove(sock)
	if cleanup != nil {
		cleanup()
	}
	log.Printf("miya: service stopped")
	return nil
}

// lockServiceFile holds an exclusive non-shared handle to service.lock.
// Any second service process immediately receives ERROR_SHARING_VIOLATION,
// and the OS kernel releases the lock automatically on process exit.
func lockServiceFile(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return windows.InvalidHandle, errors.New("miya: a service already runs")
		}
		return windows.InvalidHandle, err
	}
	return h, nil
}
