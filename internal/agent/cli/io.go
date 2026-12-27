package cli

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// ErrImageTooLarge is returned by ReadImageAttachment when a file exceeds maxBytes.
var ErrImageTooLarge = errors.New("image too large")

// TailBuffer is a concurrency-safe io.Writer that retains the last Max bytes written.
type TailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

// NewTailBuffer creates a TailBuffer keeping up to max bytes.
func NewTailBuffer(max int) *TailBuffer {
	return &TailBuffer{max: max}
}

func (t *TailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if t.max > 0 && len(t.buf) > t.max {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *TailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

func (t *TailBuffer) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.buf...)
}

func (t *TailBuffer) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.buf)
}

// StartStdio attaches stdin/stdout pipes and starts cmd, cleaning up pipes on failure.
func StartStdio(cmd *exec.Cmd) (io.WriteCloser, io.ReadCloser, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = in.Close()
		_ = out.Close()
		return nil, nil, err
	}
	return in, out, nil
}

// ReadImageAttachment reads path if it has an image MIME type and fits within
// maxBytes, returning its media type (without parameters) and base64 payload.
// If path is not an image, isImage is false and err is nil.
func ReadImageAttachment(path string, maxBytes int64) (mimeType, b64 string, isImage bool, err error) {
	typ := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	typ, _, _ = strings.Cut(typ, ";")
	typ = strings.TrimSpace(typ)
	if !strings.HasPrefix(typ, "image/") {
		return "", "", false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", "", true, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", "", true, err
	}
	if int64(len(data)) > maxBytes {
		return "", "", true, ErrImageTooLarge
	}
	return typ, base64.StdEncoding.EncodeToString(data), true, nil
}
