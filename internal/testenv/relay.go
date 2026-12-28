package testenv

import (
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"testing"

	"tailscale.com/derp/derpserver"
	"tailscale.com/types/key"
)

// LocalRelay confines both sides of a real Tailcat pairing to a disposable
// relay. Pin the test server certificate, and skip public relay selection.
func LocalRelay(t *testing.T) {
	t.Helper()
	relay := derpserver.New(key.NewNode(), func(string, ...any) {})
	s := httptest.NewTLSServer(derpserver.Handler(relay))
	t.Cleanup(s.Close)
	t.Cleanup(func() { relay.Close() })
	t.Setenv("MIYA_DERP_URL", fmt.Sprintf("%s?stun=off&certSha256=%x", s.URL, sha256.Sum256(s.Certificate().Raw)))
}
