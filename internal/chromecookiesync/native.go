package chromecookiesync

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"miya/internal/fsutil"
)

const maxFrame = 32 << 20

func readFrame(r io.Reader, max uint32) ([]byte, error) {
	var size uint32
	if err := binary.Read(r, binary.NativeEndian, &size); err != nil {
		return nil, err
	}
	if size == 0 || size > max {
		return nil, errors.New("invalid native message size")
	}
	data := make([]byte, size)
	_, err := io.ReadFull(r, data)
	return data, err
}

func writeFrame(w io.Writer, data []byte) error {
	if err := binary.Write(w, binary.NativeEndian, uint32(len(data))); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

func RegisterHost() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Chrome's native host manifest accepts a path but no fixed arguments.
	host := filepath.Join(filepath.Dir(exe), "..", "Resources", "chrome-cookie-export", "native-host.sh")
	if info, err := os.Stat(host); err != nil || info.Mode()&0111 == 0 {
		return errors.New("the Miya bundle is missing its native messaging host")
	}
	dir := filepath.Join(home, "Library", "Application Support", "Google", "Chrome", "NativeMessagingHosts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(dir, HostName+".json"), func(f *os.File) error {
		return json.NewEncoder(f).Encode(map[string]any{
			"name": HostName, "description": "Miya Chrome Cookie Sync", "path": host,
			"type": "stdio", "allowed_origins": []string{Origin},
		})
	})
}

// RunNativeHost relays one Chrome native message over a filesystem-local
// socket. The helper never includes payloads in stderr or writes them to disk.
func RunNativeHost(origin string, in io.Reader, out io.Writer) {
	if strings.TrimSuffix(origin, "/") != strings.TrimSuffix(Origin, "/") {
		return
	}
	data, err := readFrame(in, maxFrame)
	if err != nil {
		return
	}
	conn, err := net.DialTimeout("unix", Socket(), 2*time.Second)
	if err != nil {
		_ = writeFrame(out, []byte(`{"status":"offline"}`))
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Minute))
	if writeFrame(conn, data) != nil {
		return
	}
	response, err := readFrame(conn, 64<<10)
	if err == nil {
		_ = writeFrame(out, response)
	}
}

func Listen(path string, handle func(context.Context, Request) Response) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if errors.Is(err, syscall.EADDRINUSE) {
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&os.ModeSocket != 0 {
			if peer, dialErr := net.DialTimeout("unix", path, time.Second); dialErr == nil {
				_ = peer.Close()
			} else if errors.Is(dialErr, syscall.ECONNREFUSED) && os.Remove(path) == nil {
				listener, err = net.Listen("unix", path)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	go func() {
		workers := make(chan struct{}, 4)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			select {
			case workers <- struct{}{}:
				go func() {
					defer func() { <-workers }()
					defer conn.Close()
					_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
					data, err := readFrame(conn, maxFrame)
					var request Request
					if err != nil || json.Unmarshal(data, &request) != nil {
						return
					}
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
					defer cancel()
					result, _ := json.Marshal(handle(ctx, request))
					_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
					_ = writeFrame(conn, result)
				}()
			default:
				_ = conn.Close()
			}
		}
	}()
	return listener, nil
}
