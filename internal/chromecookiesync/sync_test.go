package chromecookiesync

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func encryptTestV10(t *testing.T, key []byte, hostKey, value string, metaVersion int) []byte {
	t.Helper()
	var payload []byte
	if metaVersion >= chromeHashPrefixMinVersion {
		h := sha256.Sum256([]byte(hostKey))
		payload = append(payload, h[:]...)
	}
	payload = append(payload, []byte(value)...)
	padLen := aes.BlockSize - (len(payload) % aes.BlockSize)
	for range padLen {
		payload = append(payload, byte(padLen))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext := make([]byte, len(payload))
	cipher.NewCBCEncrypter(block, []byte(chromeIV)).CryptBlocks(ciphertext, payload)
	return append([]byte("v10"), ciphertext...)
}

func TestDecryptCookieValueVersionsAndValidation(t *testing.T) {
	key, err := DeriveKey([]byte("test-chrome-safe-storage-secret"))
	if err != nil {
		t.Fatal(err)
	}

	// Plaintext fallback when encrypted_value is empty.
	if got, ok := DecryptCookieValue(key, ".example.com", "plain-val", nil, 24); !ok || got != "plain-val" {
		t.Fatalf("plaintext cookie = (%q, %v), want (%q, true)", got, ok, "plain-val")
	}

	// Pre-Chrome 130 (meta version 23): no host hash prefix.
	encV23 := encryptTestV10(t, key, ".example.com", "session-v23", 23)
	if got, ok := DecryptCookieValue(key, ".example.com", "", encV23, 23); !ok || got != "session-v23" {
		t.Fatalf("v23 decrypt = (%q, %v), want (%q, true)", got, ok, "session-v23")
	}

	// Chrome 130+ (meta version 24): 32-byte SHA-256(host_key) prefix.
	encV24 := encryptTestV10(t, key, "app.example.com", "session-v24", 24)
	if got, ok := DecryptCookieValue(key, "app.example.com", "", encV24, 24); !ok || got != "session-v24" {
		t.Fatalf("v24 decrypt = (%q, %v), want (%q, true)", got, ok, "session-v24")
	}

	// Empty cookie value under v24 still decrypts to empty string.
	encEmpty := encryptTestV10(t, key, ".example.com", "", 24)
	if got, ok := DecryptCookieValue(key, ".example.com", "", encEmpty, 24); !ok || got != "" {
		t.Fatalf("v24 empty decrypt = (%q, %v), want (\"\", true)", got, ok)
	}

	// Mismatched host_key under v24 is rejected.
	if _, ok := DecryptCookieValue(key, "other.example.com", "", encV24, 24); ok {
		t.Fatal("accepted v24 cookie with wrong host_key hash")
	}

	// Wrong key is rejected.
	wrongKey, err := DeriveKey([]byte("different-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := DecryptCookieValue(wrongKey, "app.example.com", "", encV24, 24); ok {
		t.Fatal("accepted cookie decrypted with wrong key")
	}

	// Unsupported version prefix is rejected.
	badPrefix := append([]byte("v20"), encV24[3:]...)
	if _, ok := DecryptCookieValue(key, "app.example.com", "", badPrefix, 24); ok {
		t.Fatal("accepted unsupported v20 prefix")
	}
}

func TestConvertRawCookieAttributes(t *testing.T) {
	key, err := DeriveKey([]byte("cookie-secret"))
	if err != nil {
		t.Fatal(err)
	}
	expiresUnix := int64(2000000000)
	expiresChrome := expiresUnix*1_000_000 + chromeEpochDeltaMicros

	// Domain persistent cookie.
	got, ok := ConvertRawCookie(RawCookie{
		HostKey:        ".example.com",
		Name:           "sid",
		EncryptedValue: encryptTestV10(t, key, ".example.com", "abc123", 24),
		Path:           "/app",
		ExpiresUTC:     expiresChrome,
		IsSecure:       true,
		IsHTTPOnly:     true,
		SameSite:       0,
		HasExpires:     true,
	}, key, 24)
	if !ok {
		t.Fatal("domain cookie rejected")
	}
	if got.HostOnly || got.Domain != ".example.com" || got.Value != "abc123" || got.SameSite != "no_restriction" ||
		got.ExpirationDate == nil || int64(*got.ExpirationDate) != expiresUnix {
		t.Fatalf("unexpected domain cookie: %+v", got)
	}

	// Host-only session cookie.
	got, ok = ConvertRawCookie(RawCookie{
		HostKey:        "app.example.com",
		Name:           "__Host-sess",
		EncryptedValue: encryptTestV10(t, key, "app.example.com", "xyz", 24),
		Path:           "/",
		IsSecure:       true,
		SameSite:       -1,
		HasExpires:     false,
	}, key, 24)
	if !ok {
		t.Fatal("session cookie rejected")
	}
	if !got.HostOnly || got.SameSite != "unspecified" || got.ExpirationDate != nil {
		t.Fatalf("unexpected session cookie: %+v", got)
	}

	// Partitioned and nameless cookies are skipped.
	if _, ok := ConvertRawCookie(RawCookie{
		HostKey:      ".example.com",
		Name:         "part",
		Value:        "1",
		Path:         "/",
		SameSite:     1,
		PartitionKey: "https://outer.example",
	}, key, 24); ok {
		t.Fatal("partitioned cookie accepted")
	}
	if _, ok := ConvertRawCookie(RawCookie{HostKey: ".example.com", Name: "", Value: "1", Path: "/", SameSite: 1}, key, 24); ok {
		t.Fatal("nameless cookie accepted")
	}
}

func TestDiscoverProfilesSortingLabelsAndValidation(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"Default", "Profile 1", "Profile 2", "Profile 10", "System Profile", "Guest Profile"} {
		sub := filepath.Join(dir, p)
		if err := os.MkdirAll(sub, 0700); err != nil {
			t.Fatal(err)
		}
		cookiePath := filepath.Join(sub, "Cookies")
		if p == "Profile 10" {
			if err := os.MkdirAll(filepath.Join(sub, "Network"), 0700); err != nil {
				t.Fatal(err)
			}
			cookiePath = filepath.Join(sub, "Network", "Cookies")
		}
		if err := os.WriteFile(cookiePath, []byte("placeholder"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	localState := `{
		"profile": {
			"last_used": "Profile 2",
			"info_cache": {
				"Default": {"name": "Personal", "user_name": "me@example.com"},
				"Profile 1": {"name": "Work", "user_name": ""},
				"Profile 2": {"name": "Work", "user_name": ""},
				"Missing": {"name": "Deleted", "user_name": ""}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(dir, "Local State"), []byte(localState), 0600); err != nil {
		t.Fatal(err)
	}

	profiles, lastUsed, err := DiscoverProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if lastUsed != "Profile 2" {
		t.Fatalf("lastUsed = %q, want Profile 2", lastUsed)
	}
	wantDirs := []string{"Default", "Profile 1", "Profile 2", "Profile 10"}
	if len(profiles) != len(wantDirs) {
		t.Fatalf("got %d profiles (%+v), want %d", len(profiles), profiles, len(wantDirs))
	}
	for i, want := range wantDirs {
		if profiles[i].Dir != want {
			t.Fatalf("profiles[%d].Dir = %q, want %q", i, profiles[i].Dir, want)
		}
	}
	if profiles[0].Label != "Personal (me@example.com)" {
		t.Fatalf("Default label = %q", profiles[0].Label)
	}
	if profiles[1].Label != "Work [Profile 1]" || profiles[2].Label != "Work [Profile 2]" {
		t.Fatalf("duplicate labels not disambiguated: %q, %q", profiles[1].Label, profiles[2].Label)
	}
	if PickDefaultProfile(profiles, lastUsed) != "Profile 2" {
		t.Fatalf("PickDefaultProfile did not prefer lastUsed")
	}
	if PickDefaultProfile(profiles, "Missing") != "Default" {
		t.Fatalf("PickDefaultProfile did not fall back to Default")
	}
	if ValidProfileDir("../Default") || ValidProfileDir("a/b") || ValidProfileDir("..") || ValidProfileDir("") {
		t.Fatal("unsafe profile directory accepted")
	}
}

func TestReadSQLiteAndReaderEndToEndOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("purego libsqlite3 reader is darwin-only")
	}
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 CLI not available to build fixture")
	}

	chromeDir := t.TempDir()
	profDir := filepath.Join(chromeDir, "Default")
	if err := os.MkdirAll(profDir, 0700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(profDir, "Cookies")

	password := []byte("fixture-keychain-password")
	key, err := DeriveKey(password)
	if err != nil {
		t.Fatal(err)
	}
	expiresChrome := int64(2000000000)*1_000_000 + chromeEpochDeltaMicros
	enc1 := hex.EncodeToString(encryptTestV10(t, key, ".example.com", "secret-token", 24))
	enc2 := hex.EncodeToString(encryptTestV10(t, key, "app.example.com", "host-token", 24))
	badEnc := hex.EncodeToString([]byte("v20not-supported-at-all"))

	sqlScript := `
PRAGMA journal_mode=WAL;
CREATE TABLE meta(key LONGVARCHAR NOT NULL UNIQUE PRIMARY KEY, value LONGVARCHAR);
INSERT INTO meta(key, value) VALUES ('version', '24');
CREATE TABLE cookies(
	creation_utc INTEGER NOT NULL,
	host_key TEXT NOT NULL,
	top_frame_site_key TEXT NOT NULL,
	name TEXT NOT NULL,
	value TEXT NOT NULL,
	encrypted_value BLOB NOT NULL,
	path TEXT NOT NULL,
	expires_utc INTEGER NOT NULL,
	is_secure INTEGER NOT NULL,
	is_httponly INTEGER NOT NULL,
	last_access_utc INTEGER NOT NULL,
	has_expires INTEGER NOT NULL,
	is_persistent INTEGER NOT NULL,
	priority INTEGER NOT NULL,
	samesite INTEGER NOT NULL
);
INSERT INTO cookies VALUES (1, '.example.com', '', 'auth', '', X'` + enc1 + `', '/', ` + strconv.FormatInt(expiresChrome, 10) + `, 1, 1, 1, 1, 1, 1, 0);
INSERT INTO cookies VALUES (2, 'app.example.com', '', '__Host-id', '', X'` + enc2 + `', '/', 0, 1, 0, 1, 0, 0, 1, 2);
INSERT INTO cookies VALUES (3, '.example.com', 'https://outer.test', 'partitioned', '', X'` + enc1 + `', '/', 0, 1, 0, 1, 0, 0, 1, 1);
INSERT INTO cookies VALUES (4, '.example.com', '', 'unsupported', '', X'` + badEnc + `', '/', 0, 1, 0, 1, 0, 0, 1, 1);
`
	cmd := exec.Command(sqliteBin, dbPath)
	cmd.Stdin = strings.NewReader(sqlScript)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sqlite3 fixture failed: %v\n%s", err, out)
	}

	var pwCalls atomic.Int32
	reader := NewReader(chromeDir)
	reader.readPassword = func() ([]byte, error) {
		pwCalls.Add(1)
		return append([]byte(nil), password...), nil
	}

	cookies, skipped, err := reader.ReadProfile(context.Background(), "Default")
	if err != nil {
		t.Fatalf("ReadProfile failed: %v", err)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d, want 1 (unsupported v20)", skipped)
	}
	if len(cookies) != 2 {
		t.Fatalf("got %d cookies (%+v), want 2", len(cookies), cookies)
	}
	if cookies[0].Name != "auth" || cookies[0].Value != "secret-token" || cookies[0].HostOnly || cookies[0].SameSite != "no_restriction" {
		t.Fatalf("unexpected first cookie: %+v", cookies[0])
	}
	if cookies[1].Name != "__Host-id" || cookies[1].Value != "host-token" || !cookies[1].HostOnly || cookies[1].SameSite != "strict" || cookies[1].ExpirationDate != nil {
		t.Fatalf("unexpected second cookie: %+v", cookies[1])
	}

	// Second read reuses cached key without hitting Keychain again.
	if _, _, err := reader.ReadProfile(context.Background(), "Default"); err != nil {
		t.Fatalf("second ReadProfile failed: %v", err)
	}
	if got := pwCalls.Load(); got != 1 {
		t.Fatalf("password read %d times, want 1 (cached)", got)
	}
}

func TestManagerSchedulerAndAuthDeniedPause(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "chrome-cookie-sync.json")
	manager := New(settingsPath)

	if err := manager.Configure(false, 5, "Default"); err != nil {
		t.Fatal(err)
	}
	persisted := New(settingsPath).State()
	if persisted.Disabled || persisted.Minutes != 5 || persisted.Profile != "Default" {
		t.Fatalf("settings not persisted: %+v", persisted.Settings)
	}

	// Keychain denial pauses automatic background retries until manual retry.
	var reads atomic.Int32
	denied := make(chan struct{}, 1)
	stop := manager.Start(
		func(_ context.Context, profile string) ([]Cookie, int, error) {
			reads.Add(1)
			select {
			case denied <- struct{}{}:
			default:
			}
			return nil, 0, ErrKeychainDenied
		},
		func(_ context.Context, _ []Cookie) (Report, error) {
			t.Error("apply should not run when read fails")
			return Report{}, nil
		},
		nil,
	)
	defer stop()

	select {
	case <-denied:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not run initial sync")
	}
	// Wait briefly for state update and ensure it does not spin-retry after denial.
	deadline := time.Now().Add(time.Second)
	for !manager.State().AuthDenied && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !manager.State().AuthDenied || !manager.State().Problem {
		t.Fatalf("expected AuthDenied and Problem, got %+v", manager.State())
	}
	time.Sleep(80 * time.Millisecond)
	if got := reads.Load(); got != 1 {
		t.Fatalf("scheduler retried %d times after Keychain denial, want 1", got)
	}

	// Manual SyncNow clears AuthDenied on success and combines skipped counts.
	report, err := manager.SyncNow(
		context.Background(),
		func(_ context.Context, profile string) ([]Cookie, int, error) {
			if profile != "Default" {
				t.Errorf("unexpected profile %q", profile)
			}
			return []Cookie{{Name: "a", Value: "1", Domain: ".example.com", Path: "/", SameSite: "lax"}}, 2, nil
		},
		func(_ context.Context, cookies []Cookie) (Report, error) {
			return Report{Imported: len(cookies), Skipped: 1}, nil
		},
	)
	if err != nil {
		t.Fatalf("manual SyncNow failed: %v", err)
	}
	if report.Imported != 1 || report.Skipped != 3 {
		t.Fatalf("report = %+v, want {Imported:1 Skipped:3}", report)
	}
	if state := manager.State(); state.AuthDenied || state.Problem || state.Running {
		t.Fatalf("unexpected state after success: %+v", state)
	}
}
