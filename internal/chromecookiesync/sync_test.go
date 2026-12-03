package chromecookiesync

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncRequiresEnabledSettingsAuthorizedProfileAndFreshToken(t *testing.T) {
	t.Setenv("MIYA_DIR", t.TempDir())
	manager := New(filepath.Join(t.TempDir(), "chrome-settings.json"))
	const profile = "a1111111-b222-c333-d444-e55555555555"
	const other = "11111111-2222-3333-4444-555555555555"
	writes := 0
	listener, err := Listen(Socket(), func(ctx context.Context, req Request) Response {
		return manager.Handle(ctx, req, func(_ context.Context, cookies json.RawMessage) (Report, error) {
			writes++
			if string(cookies) != `[{"value":"test-only"}]` {
				t.Errorf("payload changed")
			}
			return Report{Imported: 1}, nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	call := func(origin string, req Request) Response {
		t.Helper()
		data, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		var in, out bytes.Buffer
		if err := writeFrame(&in, data); err != nil {
			t.Fatal(err)
		}
		RunNativeHost(origin, &in, &out)
		payload, err := readFrame(&out, 1<<16)
		if err == io.EOF && origin != Origin {
			return Response{}
		}
		var response Response
		if err != nil || json.Unmarshal(payload, &response) != nil {
			t.Fatalf("invalid native response: %v", err)
		}
		if strings.Contains(string(payload), "test-only") {
			t.Fatal("native response returned cookie data")
		}
		return response
	}
	assertStatus := func(req Request, status string) Response {
		t.Helper()
		got := call(Origin, req)
		if got.Status != status {
			t.Fatalf("%s returned %q, want %q", req.Action, got.Status, status)
		}
		return got
	}
	assertStatus(Request{Action: "authorize", Profile: profile}, "disabled")
	if err := manager.Configure(false, 5); err != nil {
		t.Fatal(err)
	}
	assertStatus(Request{Action: "check", Profile: profile}, "other_profile")
	if got := call("chrome-extension://other/", Request{Action: "authorize", Profile: profile}); got.Status != "" {
		t.Fatal("native host accepted another extension")
	}
	assertStatus(Request{Action: "authorize", Profile: profile}, "connected")
	assertStatus(Request{Action: "authorize", Profile: other}, "other_profile")
	token := assertStatus(Request{Action: "check", Profile: profile}, "due").Token
	update := Request{Action: "sync", Profile: profile, Token: token, Cookies: json.RawMessage(`[{"value":"test-only"}]`)}
	assertStatus(update, "synced")
	assertStatus(update, "stale")
	assertStatus(Request{Action: "check", Profile: profile}, "waiting")
	if err := manager.Configure(true, 5); err != nil {
		t.Fatal(err)
	}
	assertStatus(Request{Action: "check", Profile: profile}, "disabled")
	if writes != 1 {
		t.Fatalf("got %d writes, want 1", writes)
	}
	persisted := New(manager.path).State()
	if !persisted.Disabled || persisted.Minutes != 5 || persisted.Profile != profile {
		t.Fatalf("settings not persisted: %+v", persisted.Settings)
	}
}
