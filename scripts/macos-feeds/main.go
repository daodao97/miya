// Command macos-feeds verifies MyGo's universal update and its two Mac feeds.
// With -sign it first creates the architecture feeds from the verified archive.
//
//	go run ./scripts/macos-feeds [-sign] build/darwin-universal
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

type config struct {
	Identifier string
	Version    string
	Updates    struct {
		GitHub     string
		PublicKey  string
		PublicKeys map[string]string
	}
}

// Only full archives are shared. Deltas and additional signatures would need
// separate target-specific validation and signing too.
type manifest struct {
	Version    string          `json:"version"`
	Notes      string          `json:"notes,omitempty"`
	Changelog  json.RawMessage `json:"changelog,omitempty"`
	Date       string          `json:"date,omitempty"`
	URL        string          `json:"url"`
	Size       int64           `json:"size"`
	Signature  string          `json:"signature"`
	Signature2 string          `json:"signature2"`
}

func main() {
	log.SetFlags(0)
	sign := flag.Bool("sign", false, "sign the two architecture feeds using MYGO_UPDATER_PRIVATE_KEY")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: macos-feeds [-sign] directory")
	}
	data, err := os.ReadFile("mygo.json")
	if err != nil {
		log.Fatal(err)
	}
	var c config
	if err := json.Unmarshal(data, &c); err != nil {
		log.Fatal(err)
	}
	if err := feeds(c, flag.Arg(0), *sign); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Verified macOS %s updates for universal, arm64 and amd64\n", c.Version)
}

// MyGo internal/update.File.Statement, with Kind=archive and no From.
// Verify the original MyGo output before signing anything. If the upstream
// format or build target changes, stop the release instead of guessing.
func statement(c config, target string, digest []byte) []byte {
	return fmt.Appendf(nil, "mygo-update-file-2\napp %s\nkind archive\ntarget %s\nversion %s\nfrom \nsha256 %x\n",
		c.Identifier, target, c.Version, digest)
}

func verify(pub ed25519.PublicKey, msg []byte, encoded string) bool {
	sig, err := base64.StdEncoding.DecodeString(encoded)
	return err == nil && ed25519.Verify(pub, msg, sig)
}

func signingKey(pub ed25519.PublicKey) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("MYGO_UPDATER_PRIVATE_KEY")))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, errors.New("missing or invalid MYGO_UPDATER_PRIVATE_KEY")
	}
	key := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
	if !key.Equal(ed25519.PrivateKey(raw)) || !pub.Equal(key.Public()) {
		return nil, errors.New("update signing key does not match mygo.json")
	}
	return key, nil
}

func feeds(c config, dir string, sign bool) error {
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(c.Updates.PublicKey))
	if err != nil || len(pub) != ed25519.PublicKeySize || c.Identifier == "" || c.Version == "" || c.Updates.GitHub == "" {
		return errors.New("invalid macOS update configuration in mygo.json")
	}
	if len(c.Updates.PublicKeys) != 0 {
		return errors.New("additional update signing algorithms require per-target signatures")
	}
	name := "miya-" + c.Version + "-darwin-universal.tar.gz"
	url := "https://github.com/" + c.Updates.GitHub + "/releases/download/v" + c.Version + "/" + name
	archive, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer archive.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, archive)
	if err != nil {
		return err
	}
	digest := hash.Sum(nil)
	path := func(target string) string { return filepath.Join(dir, "update-"+target+".json") }
	check := func(target string) (manifest, error) {
		var m manifest
		f, err := os.Open(path(target))
		if err != nil {
			return m, err
		}
		defer f.Close()
		dec := json.NewDecoder(f)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil {
			return m, fmt.Errorf("%s manifest: %w", target, err)
		}
		if dec.Decode(new(any)) != io.EOF {
			return m, fmt.Errorf("%s manifest has trailing data", target)
		}
		if m.Version != c.Version || m.URL != url || m.Size != size || size == 0 {
			return m, fmt.Errorf("%s manifest does not match %s", target, name)
		}
		if !verify(pub, digest, m.Signature) || !verify(pub, statement(c, target, digest), m.Signature2) {
			return m, fmt.Errorf("%s: invalid MyGo archive signature for %s", target, name)
		}
		return m, nil
	}
	m, err := check("darwin-universal")
	if err != nil {
		return err
	}
	var key ed25519.PrivateKey
	if sign {
		key, err = signingKey(pub)
		if err != nil {
			return err
		}
	}
	for _, target := range []string{"darwin-arm64", "darwin-amd64"} {
		if sign {
			m.Signature2 = base64.StdEncoding.EncodeToString(ed25519.Sign(key, statement(c, target, digest)))
			data, err := json.MarshalIndent(m, "", "  ")
			if err != nil {
				return err
			}
			if err := os.WriteFile(path(target), append(data, '\n'), 0644); err != nil {
				return err
			}
		}
		if _, err := check(target); err != nil {
			return err
		}
	}
	return nil
}
