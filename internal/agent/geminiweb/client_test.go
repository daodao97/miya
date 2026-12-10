package geminiweb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"miya/internal/chat/model"
)

func TestConversationIDAndURL(t *testing.T) {
	httpOrigin := strings.Replace(origin, "https://", "http://", 1)
	userOrigin := strings.Replace(origin, "https://", "https://user@", 1)

	cases := []struct {
		input   string
		wantID  string
		wantURL string
	}{
		{
			input:   origin + "/app/abc123",
			wantID:  "app-abc123",
			wantURL: origin + "/app/abc123",
		},
		{
			input:   "  " + origin + "/devmode/my-chat_01/?hl=en#top  ",
			wantID:  "devmode-my-chat_01",
			wantURL: origin + "/devmode/my-chat_01",
		},
		{
			input:   origin + "/u/0/app/abc-123/",
			wantID:  "u0-app-abc-123",
			wantURL: origin + "/u/0/app/abc-123",
		},
		{
			input:   origin + "/u/2/devmode/sess_99",
			wantID:  "u2-devmode-sess_99",
			wantURL: origin + "/u/2/devmode/sess_99",
		},
		{input: httpOrigin + "/app/abc123"},
		{input: "https://example.invalid/app/abc123"},
		{input: userOrigin + "/app/abc123"},
		{input: origin + "/app/"},
		{input: origin + "/u/abc/app/123"},
		{input: origin + "/app/a/b"},
		{input: origin + "/other/123"},
	}

	for _, tc := range cases {
		gotID := ConversationID(tc.input)
		if gotID != tc.wantID {
			t.Errorf("ConversationID(%q) = %q, want %q", tc.input, gotID, tc.wantID)
		}
		gotURL := ConversationURL(gotID)
		if gotURL != tc.wantURL {
			t.Errorf("ConversationURL(%q) = %q, want %q", gotID, gotURL, tc.wantURL)
		}
	}

	for _, badID := range []string{"", "app-", "../etc/passwd", "u1-other-abc", "u1-app-a/b", "app-a/b"} {
		if got := ConversationURL(badID); got != "" {
			t.Errorf("ConversationURL(%q) = %q, want empty", badID, got)
		}
	}
}

func TestHistoryRoundTrip(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	id := "u1-app-history_test"

	if msgs, err := History(id); err != nil || len(msgs) != 0 {
		t.Fatalf("History(missing) = %+v, %v", msgs, err)
	}
	want := []model.Message{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Kind: "agentMessage", Content: "world", Status: "completed"},
	}
	if err := saveHistory(model.Thread{ServerID: id, Messages: want}); err != nil {
		t.Fatalf("saveHistory: %v", err)
	}
	got, err := History(id)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(got) != 2 || got[0].Content != "hello" || got[1].Content != "world" {
		t.Fatalf("History = %+v, want %+v", got, want)
	}
	if _, err := History("invalid"); err == nil {
		t.Fatal("History(invalid) expected error")
	}
}

func TestAskTimeoutAndGracefulCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell and SIGTERM test")
	}

	t.Run("passes timeout derived from context deadline", func(t *testing.T) {
		dir := t.TempDir()
		argsFile := filepath.Join(dir, "args.txt")
		bin := filepath.Join(dir, "gemini-web")
		targetURL := origin + "/u/1/app/demo"
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\nprintf '{\"url\":\"" + targetURL + "\",\"response\":\"ok\"}\\n'\n"
		if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		reply, sessionID, err := ask(ctx, bin, targetURL, "u1-app-demo", "ping")
		if err != nil || reply != "ok" || sessionID != "u1-app-demo" {
			t.Fatalf("ask = (%q, %q, %v), want (\"ok\", \"u1-app-demo\", nil)", reply, sessionID, err)
		}
		raw, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(args) != 5 || args[0] != "ask" || args[1] != "--url" || args[2] != targetURL || args[3] != "--timeout" {
			t.Fatalf("unexpected args: %q", args)
		}
		if args[4] != "79" && args[4] != "80" {
			t.Fatalf("unexpected timeout arg: %q", args[4])
		}
	})

	t.Run("sends SIGTERM before killing on cancel", func(t *testing.T) {
		dir := t.TempDir()
		termMarker := filepath.Join(dir, "got-sigterm")
		readyMarker := filepath.Join(dir, "ready")
		bin := filepath.Join(dir, "gemini-web")
		script := "#!/bin/sh\ntrap 'echo yes > " + termMarker + "; exit 143' TERM\necho ready > " + readyMarker + "\nwhile true; do sleep 0.05; done\n"
		if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, _, err := ask(ctx, bin, origin+"/app/demo", "app-demo", "ping")
			done <- err
		}()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(readyMarker); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		err := <-done
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ask err = %v, want context.Canceled", err)
		}
		if _, err := os.Stat(termMarker); err != nil {
			t.Fatalf("expected child process to receive SIGTERM: %v", err)
		}
	})
}
