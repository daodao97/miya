package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func allowInDir(t *testing.T, dir string) func(string) bool {
	t.Helper()
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return func(resolved string) bool {
		rel, err := filepath.Rel(root, resolved)
		return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
}

func TestRemoteFileRequiresLivePairingAndServesReadOnly(t *testing.T) {
	desk, phone, hub := attachmentPair(t, nil)
	dir := t.TempDir()
	hub.allowRemoteFile = allowInDir(t, dir)
	const name = "截图 #15.txt"
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	escapingLink := filepath.Join(dir, "escape.txt")
	if err := os.Symlink(outside, escapingLink); err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return phone.DialFiles(ctx)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	request := func(method, path string, auth, download bool, byteRange string, want int) (*http.Response, string) {
		t.Helper()
		query := url.Values{"path": {path}}
		if download {
			query.Set("download", "1")
		}
		req, err := http.NewRequest(method, "http://desktop"+RemoteFileEndpoint+"?"+query.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if auth {
			phone.AuthorizeRemoteFile(req)
		}
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s %q: status %d, body %q, err %v. Want status %d", method, path, resp.StatusCode, body, err, want)
		}
		return resp, string(body)
	}
	request(http.MethodGet, file, false, false, "", http.StatusNotFound)
	request(http.MethodPut, file, true, false, "", http.StatusMethodNotAllowed)
	request(http.MethodGet, dir, true, false, "", http.StatusNotFound)
	request(http.MethodGet, name, true, false, "", http.StatusBadRequest)
	request(http.MethodGet, outside, true, false, "", http.StatusForbidden)
	request(http.MethodGet, escapingLink, true, false, "", http.StatusForbidden)
	resp, body := request(http.MethodGet, file, true, false, "bytes=1-3", http.StatusPartialContent)
	if body != "ell" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected range response: %q, %v", body, resp.Header)
	}
	resp, _ = request(http.MethodHead, file, true, true, "", http.StatusOK)
	disposition, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != name {
		t.Fatalf("unexpected download headers: %v", resp.Header)
	}
	desk.Close()
	request(http.MethodGet, file, true, false, "", http.StatusNotFound)
}

func TestRemoteFileFailsClosedWithoutAllowlist(t *testing.T) {
	_, phone, _ := attachmentPair(t, nil)
	file := filepath.Join(t.TempDir(), "data.txt")
	if err := os.WriteFile(file, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return phone.DialFiles(ctx)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	req, err := http.NewRequest(http.MethodGet, "http://desktop"+RemoteFileEndpoint+"?"+url.Values{"path": {file}}.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	phone.AuthorizeRemoteFile(req)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("nil allowlist status = %d, want %d", resp.StatusCode, http.StatusForbidden)
	}
}

func TestLANUDPHubFlowCapAndDeadlineAndShortBuffer(t *testing.T) {
	hub := startLANUDPHub(0, func(net.Conn) {})
	if hub == nil {
		t.Fatal("startLANUDPHub returned nil")
	}
	defer hub.close()

	ekm := bytes.Repeat([]byte{0x42}, 64)
	flows := make([]*lanServerUDPFlow, 0, lanUDPMaxFlows)
	for range lanUDPMaxFlows {
		_, f, err := hub.registerFlow(ekm)
		if err != nil {
			t.Fatalf("registerFlow: %v", err)
		}
		flows = append(flows, f)
	}
	if _, _, err := hub.registerFlow(ekm); !errors.Is(err, errTooManyUDPFlows) {
		t.Fatalf("expected errTooManyUDPFlows, got %v", err)
	}

	// Verify SetReadDeadline wakes a blocked lanServerUDPFlow.Read promptly.
	f := flows[0]
	readErr := make(chan error, 1)
	go func() {
		var buf [16]byte
		_, err := f.Read(buf[:])
		readErr <- err
	}()
	time.Sleep(20 * time.Millisecond)
	_ = f.SetReadDeadline(time.Now().Add(-time.Second))
	select {
	case err := <-readErr:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("Read error = %v, want os.ErrDeadlineExceeded", err)
		}
	case <-time.After(time.Second):
		t.Fatal("SetReadDeadline did not wake blocked lanServerUDPFlow.Read")
	}

	// Verify lanClientUDPConn.Read handles empty and short buffers without panicking.
	clientSock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer clientSock.Close()
	serverSock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer serverSock.Close()
	sendAEAD, recvAEAD, err := newAEADPair(ekm, true)
	if err != nil {
		t.Fatal(err)
	}
	c := &lanClientUDPConn{
		conn:     clientSock,
		flowID:   99,
		sendAEAD: recvAEAD,
		recvAEAD: sendAEAD,
	}
	send := func(seq uint64, msg string) {
		wire := sealUDPDatagram(nil, sendAEAD, 99, seq, []byte(msg))
		if _, err := serverSock.WriteToUDP(wire, clientSock.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
	}
	send(1, "hello world")
	if n, err := c.Read(nil); n != 0 || !errors.Is(err, io.ErrShortBuffer) {
		t.Fatalf("Read(nil) = (%d, %v), want (0, io.ErrShortBuffer)", n, err)
	}
	send(2, "hello world")
	small := make([]byte, 5)
	if n, err := c.Read(small); n != 5 || !errors.Is(err, io.ErrShortBuffer) || string(small) != "hello" {
		t.Fatalf("Read(small) = (%d, %v, %q), want (5, io.ErrShortBuffer, \"hello\")", n, err, small)
	}
}
