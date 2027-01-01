package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The real v0.1.11 MyGo output pins the wire format independently of our signer.
// All three published manifests originally carried this same signature2.
func TestUniversalSignatureIsTargetSpecific(t *testing.T) {
	pub, err := base64.StdEncoding.DecodeString("p695dgWtjT/8eulkCbReOvamkC3wBjeTd8W9C7EqcaI=")
	if err != nil {
		t.Fatal(err)
	}
	digest, err := hex.DecodeString("327dec1eee82343654508b569cac0489a963e252b14834087ec4108f7842471e")
	if err != nil {
		t.Fatal(err)
	}
	const sig = "YcD60TVFIWkW584rrJbJ3boOOVg3HIHSxiH1TPuic/F1C1XO9RpuTjroB5MEkmm15YJ15VN/Bl4HQJB89CppBg=="
	c := config{Identifier: "com.daodao.miya", Version: "0.1.11"}
	for _, target := range []string{"darwin-universal", "darwin-arm64", "darwin-amd64"} {
		if verify(pub, statement(c, target, digest), sig) != (target == "darwin-universal") {
			t.Errorf("unexpected v0.1.11 verification result for %s", target)
		}
	}
}

func fixture(t *testing.T) (config, string, manifest) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MYGO_UPDATER_PRIVATE_KEY", base64.StdEncoding.EncodeToString(key))
	c := config{Identifier: "com.example.test", Version: "1.2.3"}
	c.Updates.PublicKey = base64.StdEncoding.EncodeToString(pub)
	c.Updates.GitHub = "example/test"
	dir := t.TempDir()
	const name = "miya-1.2.3-darwin-universal.tar.gz"
	data := []byte("test archive contents")
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	sign := func(msg []byte) string {
		return base64.StdEncoding.EncodeToString(ed25519.Sign(key, msg))
	}
	m := manifest{
		Version: c.Version, Notes: "Release notes", Date: "2026-12-30T12:25:57Z",
		URL: "https://github.com/example/test/releases/download/v1.2.3/" + name, Size: int64(len(data)),
		Signature: sign(sum[:]), Signature2: sign(statement(c, "darwin-universal", sum[:])),
	}
	return c, dir, m
}

func writeFeed(t *testing.T, dir, target string, m manifest) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update-darwin-"+target+".json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMacFeeds(t *testing.T) {
	c, dir, m := fixture(t)
	original := writeFeed(t, dir, "universal", m)
	writeFeed(t, dir, "arm64", m)
	writeFeed(t, dir, "amd64", m)
	if err := feeds(c, dir, false); err == nil {
		t.Fatal("copied universal feeds passed verification")
	}
	if err := feeds(c, dir, true); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MYGO_UPDATER_PRIVATE_KEY", "")
	if err := feeds(c, dir, false); err != nil {
		t.Fatal(err)
	}
	primary, err := os.ReadFile(filepath.Join(dir, "update-darwin-universal.json"))
	if err != nil || !bytes.Equal(primary, original) {
		t.Fatalf("original manifest changed: %v", err)
	}
	var arm manifest
	for _, arch := range []string{"arm64", "amd64"} {
		b, err := os.ReadFile(filepath.Join(dir, "update-darwin-"+arch+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var got manifest
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got.URL != m.URL || got.Size != m.Size || got.Signature != m.Signature || got.Notes != m.Notes || got.Date != m.Date || got.Signature2 == m.Signature2 {
			t.Errorf("unexpected %s feed: %+v", arch, got)
		}
		if arch == "arm64" {
			arm = got
		}
	}
	writeFeed(t, dir, "amd64", arm)
	if err := feeds(c, dir, false); err == nil {
		t.Fatal("Intel feed accepted an Apple silicon signature")
	}
}

func TestRefuseToSignInvalidSource(t *testing.T) {
	for _, name := range []string{"archive", "version", "url", "size", "signature", "signature2", "missing key", "wrong key"} {
		t.Run(name, func(t *testing.T) {
			c, dir, m := fixture(t)
			switch name {
			case "archive":
				if err := os.WriteFile(filepath.Join(dir, filepath.Base(m.URL)), bytes.Repeat([]byte{'x'}, int(m.Size)), 0600); err != nil {
					t.Fatal(err)
				}
			case "version":
				m.Version = "1.2.4"
			case "url":
				m.URL = "https://example.org/other.tar.gz"
			case "size":
				m.Size++
			case "signature":
				m.Signature = m.Signature2
			case "signature2":
				m.Signature2 = m.Signature
			case "missing key":
				t.Setenv("MYGO_UPDATER_PRIVATE_KEY", "")
			case "wrong key":
				_, key, err := ed25519.GenerateKey(nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv("MYGO_UPDATER_PRIVATE_KEY", base64.StdEncoding.EncodeToString(key))
			}
			writeFeed(t, dir, "universal", m)
			if err := feeds(c, dir, true); err == nil {
				t.Fatal("unexpectedly signed feeds")
			}
			for _, arch := range []string{"arm64", "amd64"} {
				if _, err := os.Stat(filepath.Join(dir, "update-darwin-"+arch+".json")); !os.IsNotExist(err) {
					t.Fatalf("unexpected feed for %s: %v", arch, err)
				}
			}
		})
	}
}
