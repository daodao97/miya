package account

import (
	"regexp"
	"strings"
)

var (
	decimal        = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	scientificZero = regexp.MustCompile(`^-?0+(\.0+)?[eE][+-]?[0-9]+$`)
)

// FormatBalance shows a credit balance as Codex reports it, a decimal string
// such as "62500.0000000000" or scientific zero "0E-10", without trailing
// fractional zeros: "62500", "12.5", "0". Anything else is shown as it is.
func FormatBalance(s string) string {
	t := strings.TrimSpace(s)
	if scientificZero.MatchString(t) {
		return "0"
	}
	if !decimal.MatchString(t) || !strings.Contains(t, ".") {
		return s
	}
	t = strings.TrimRight(strings.TrimRight(t, "0"), ".")
	if t == "-0" {
		t = "0"
	}
	return t
}
