package desktopui

import (
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

var errInvalidChromeCookie = errors.New("invalid Chrome cookie")

type chromeCookie struct {
	Name           string   `json:"name"`
	Value          *string  `json:"value"`
	Domain         string   `json:"domain"`
	Path           string   `json:"path"`
	HostOnly       *bool    `json:"hostOnly"`
	Secure         bool     `json:"secure"`
	HTTPOnly       bool     `json:"httpOnly"`
	SameSite       string   `json:"sameSite"`
	ExpirationDate *float64 `json:"expirationDate"`
}

func validCookieHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	ascii, err := idna.Lookup.ToASCII(host)
	return err == nil && ascii == host && host != "" && !strings.HasSuffix(host, ".")
}

func (entry chromeCookie) asCookie() (mygo.Cookie, error) {
	domain := strings.TrimPrefix(entry.Domain, ".")
	if strings.HasPrefix(domain, "[") && strings.HasSuffix(domain, "]") {
		domain = domain[1 : len(domain)-1]
	}
	if entry.HostOnly == nil || !validCookieHost(domain) {
		return mygo.Cookie{}, errInvalidChromeCookie
	}
	if !*entry.HostOnly {
		suffix, _ := publicsuffix.PublicSuffix(domain)
		if _, err := netip.ParseAddr(domain); err == nil || suffix == domain {
			return mygo.Cookie{}, errInvalidChromeCookie
		}
		domain = "." + domain
	}

	path := entry.Path
	if !strings.HasPrefix(path, "/") || strings.ContainsFunc(path, invalidCookieChar) ||
		entry.Name == "" || entry.Value == nil || strings.Contains(entry.Name, "=") ||
		!validCookieText(entry.Name) || !validCookieText(*entry.Value) {
		return mygo.Cookie{}, errInvalidChromeCookie
	}

	var sameSite mygo.CookieSameSite
	switch entry.SameSite {
	case "lax", "unspecified":
		sameSite = mygo.CookieSameSiteLax
	case "strict":
		sameSite = mygo.CookieSameSiteStrict
	case "no_restriction":
		sameSite = mygo.CookieSameSiteNone
	default:
		return mygo.Cookie{}, errInvalidChromeCookie
	}
	name := strings.ToLower(entry.Name)
	if (!entry.Secure && (sameSite == mygo.CookieSameSiteNone || strings.HasPrefix(name, "__secure-") || strings.HasPrefix(name, "__host-"))) ||
		(strings.HasPrefix(name, "__host-") && (!*entry.HostOnly || path != "/")) {
		return mygo.Cookie{}, errInvalidChromeCookie
	}

	cookie := mygo.Cookie{Name: entry.Name, Value: *entry.Value, Domain: domain, Path: path,
		Secure: entry.Secure, HTTPOnly: entry.HTTPOnly, SameSite: sameSite}
	if entry.ExpirationDate != nil {
		seconds := *entry.ExpirationDate
		if seconds < 0 || seconds >= 253402300800 { // End of the HTTP date year range.
			return mygo.Cookie{}, errInvalidChromeCookie
		}
		cookie.Expires = time.Unix(int64(seconds), 0).UTC()
	}
	return cookie, nil
}

func invalidCookieChar(c rune) bool { return c < 0x20 || c == 0x7f || c == ';' }

func validCookieText(text string) bool {
	return strings.TrimSpace(text) == text && !strings.ContainsFunc(text, invalidCookieChar)
}

type cookieKey struct{ name, domain, path string }

func keyOfCookie(cookie mygo.Cookie) cookieKey {
	return cookieKey{cookie.Name, cookie.Domain, cookie.Path}
}
