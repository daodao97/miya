package mobile

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"testing/synctest"

	"miya/internal/notification"
	"miya/internal/remote"
)

// An unchanged APNs token at launch arrives through Register alone.
func TestPushRegistrationWithoutTokenEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		phone, desktop := net.Pipe()
		m := &App{pushID: "phone", pushRequesting: true, pushError: "previous"}
		m.Conn = remote.NewPipeConn(phone)
		peer := remote.NewPipeConn(desktop)
		defer m.Conn.Close()
		defer peer.Close()
		m.finishPushRegistration("", "same-token", nil)
		if m.pushRequesting || m.pushError != "" || m.pushToken != "same-token" {
			t.Fatal("registration did not restore the current token")
		}
		var request remote.Request
		if err := peer.Receive(&request); err != nil {
			t.Fatal(err)
		}
		var registration notification.Registration
		if err := json.Unmarshal(request.Push, &registration); err != nil {
			t.Fatal(err)
		}
		if request.Op != "push" || registration.ID != "phone" || registration.Token != "same-token" {
			t.Fatalf("desktop got %q with %+v", request.Op, registration)
		}
	})
}

func TestPushRegistrationKeepsNewerTokenEvent(t *testing.T) {
	for _, err := range []error{nil, context.DeadlineExceeded} {
		m := &App{pushToken: "old", pushRequesting: true}
		m.setPushToken("new")
		m.finishPushRegistration("old", "old", err)
		if m.pushRequesting || m.pushToken != "new" || m.pushError != "" {
			t.Errorf("late registration (%v) displaced the token event", err)
		}
	}
}
