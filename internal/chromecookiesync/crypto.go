package chromecookiesync

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"strings"
)

const (
	chromeSalt                 = "saltysalt"
	chromeIterations           = 1003
	chromeKeyLen               = 16
	chromeIV                   = "                " // 16 ASCII spaces
	chromeEpochDeltaMicros     = int64(11644473600) * 1_000_000
	chromeHashPrefixMinVersion = 24
)

var (
	ErrUnsupported      = errors.New("Chrome cookie direct read is not supported on this platform")
	ErrKeychainDenied   = errors.New("macOS Keychain access for Chrome Safe Storage was denied")
	ErrKeychainNotFound = errors.New("Chrome Safe Storage was not found in macOS Keychain")
	ErrNoProfiles       = errors.New("no Chrome profiles were found")
	ErrSyncRunning      = errors.New("Chrome cookie sync is already running")
)

// RawCookie is a single row read directly from Chrome's Cookies SQLite table.
type RawCookie struct {
	HostKey        string
	Name           string
	Value          string
	EncryptedValue []byte
	Path           string
	ExpiresUTC     int64
	IsSecure       bool
	IsHTTPOnly     bool
	SameSite       int
	HasExpires     bool
	PartitionKey   string
}

// Cookie is a decrypted, normalized Chrome cookie ready to be validated and stored.
type Cookie struct {
	Name           string
	Value          string
	Domain         string
	Path           string
	HostOnly       bool
	Secure         bool
	HTTPOnly       bool
	SameSite       string
	ExpirationDate *float64
}

// DeriveKey derives Chrome's macOS AES-128-CBC cookie key from the Chrome Safe Storage password.
func DeriveKey(password []byte) ([]byte, error) {
	if len(password) == 0 {
		return nil, errors.New("empty Chrome Safe Storage password")
	}
	return pbkdf2.Key(sha1.New, string(password), []byte(chromeSalt), chromeIterations, chromeKeyLen)
}

// DecryptCookieValue decrypts a Chrome macOS v10 cookie value (or returns plainValue when unencrypted).
func DecryptCookieValue(key []byte, hostKey, plainValue string, encryptedValue []byte, metaVersion int) (string, bool) {
	if len(encryptedValue) == 0 {
		return plainValue, true
	}
	if len(key) != chromeKeyLen {
		return "", false
	}
	if len(encryptedValue) < 3+aes.BlockSize || string(encryptedValue[:3]) != "v10" {
		return "", false
	}
	ciphertext := encryptedValue[3:]
	if len(ciphertext)%aes.BlockSize != 0 {
		return "", false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", false
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, []byte(chromeIV)).CryptBlocks(plain, ciphertext)

	pad := int(plain[len(plain)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(plain) {
		return "", false
	}
	for i := len(plain) - pad; i < len(plain); i++ {
		if plain[i] != byte(pad) {
			return "", false
		}
	}
	plain = plain[:len(plain)-pad]

	if metaVersion >= chromeHashPrefixMinVersion {
		hostHash := sha256.Sum256([]byte(hostKey))
		if len(plain) < len(hostHash) || !bytes.Equal(plain[:len(hostHash)], hostHash[:]) {
			return "", false
		}
		plain = plain[len(hostHash):]
	}
	return string(plain), true
}

// ConvertRawCookie decrypts and normalizes one SQLite row into a transferable Cookie.
func ConvertRawCookie(raw RawCookie, key []byte, metaVersion int) (Cookie, bool) {
	if raw.Name == "" || raw.PartitionKey != "" {
		return Cookie{}, false
	}
	value, ok := DecryptCookieValue(key, raw.HostKey, raw.Value, raw.EncryptedValue, metaVersion)
	if !ok {
		return Cookie{}, false
	}
	sameSite := sameSiteString(raw.SameSite)
	if sameSite == "" {
		return Cookie{}, false
	}
	cookie := Cookie{
		Name:     raw.Name,
		Value:    value,
		Domain:   raw.HostKey,
		Path:     raw.Path,
		HostOnly: !strings.HasPrefix(raw.HostKey, "."),
		Secure:   raw.IsSecure,
		HTTPOnly: raw.IsHTTPOnly,
		SameSite: sameSite,
	}
	if raw.HasExpires && raw.ExpiresUTC > 0 {
		unixMicros := raw.ExpiresUTC - chromeEpochDeltaMicros
		if unixMicros < 0 {
			return Cookie{}, false
		}
		exp := float64(unixMicros) / 1e6
		cookie.ExpirationDate = &exp
	}
	return cookie, true
}

func sameSiteString(code int) string {
	switch code {
	case -1:
		return "unspecified"
	case 0:
		return "no_restriction"
	case 1:
		return "lax"
	case 2:
		return "strict"
	default:
		return ""
	}
}
