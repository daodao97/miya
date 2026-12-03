package desktopui

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestChromeCookieConversionPreservesScope(t *testing.T) {
	on, off := true, false
	nothing, testValue := "", "test-session"
	expiration := 2000000000.75
	tests := []struct {
		name string
		in   chromeCookie
		want mygo.Cookie
	}{
		{"host-only session", chromeCookie{Name: "__Host-session", Value: &testValue, Domain: "app.example.com",
			HostOnly: &on, Path: "/", Secure: true, HTTPOnly: true, SameSite: "unspecified"},
			mygo.Cookie{Name: "__Host-session", Value: testValue, Domain: "app.example.com", Path: "/",
				Secure: true, HTTPOnly: true, SameSite: mygo.CookieSameSiteLax}},
		{"domain and path", chromeCookie{Name: "preference", Value: &nothing, Domain: ".example.com", HostOnly: &off,
			Path: "/account", Secure: true, SameSite: "no_restriction", ExpirationDate: &expiration},
			mygo.Cookie{Name: "preference", Domain: ".example.com", Path: "/account", Secure: true,
				SameSite: mygo.CookieSameSiteNone, Expires: time.Unix(2000000000, 0).UTC()}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.in.asCookie()
			if err != nil || got != test.want {
				t.Fatalf("cookie attributes changed, error %v", err)
			}
		})
	}
}

func TestChromeCookieConversionRejectsInvalidAttributes(t *testing.T) {
	off := false
	value, invalidValue := "", "a\nb"
	input := chromeCookie{Name: "session", Value: &value, Domain: ".example.com",
		HostOnly: &off, Path: "/", Secure: true, SameSite: "no_restriction"}
	for _, test := range []struct {
		name   string
		change func(*chromeCookie)
	}{
		{"public suffix", func(c *chromeCookie) { c.Domain = ".com" }},
		{"private suffix", func(c *chromeCookie) { c.Domain = ".github.io" }},
		{"domain-scoped IP", func(c *chromeCookie) { c.Domain = ".127.0.0.1" }},
		{"unsafe path", func(c *chromeCookie) { c.Path = "/; Secure" }},
		{"invalid value", func(c *chromeCookie) { c.Value = &invalidValue }},
		{"missing value", func(c *chromeCookie) { c.Value = nil }},
		{"insecure SameSite None", func(c *chromeCookie) { c.Secure = false }},
		{"domain-scoped host prefix", func(c *chromeCookie) { c.Name = "__Host-session" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			cookie := input
			test.change(&cookie)
			if _, err := cookie.asCookie(); err == nil {
				t.Fatal("invalid cookie accepted")
			}
		})
	}
}
