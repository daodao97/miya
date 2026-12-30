package notification

import (
	"regexp"
	"strings"
)

var (
	// Authorization / Bearer / Basic headers and tokens.
	reAuthHeader = regexp.MustCompile(`(?i)\b(Authorization\s*:\s*(?:Bearer|Basic|Token)\s+)([^\s'"` + "`" + `;,]+)`)
	reBearer     = regexp.MustCompile(`(?i)\b(Bearer\s+)([A-Za-z0-9._\-~+/=]{8,})`)
	// Common API key / token prefixes.
	reTokenPrefix = regexp.MustCompile(`\b((?:sk|pk|rk|ghp|gho|ghu|ghs|glpat|xoxb|xoxp|xapp|AKIA|ASIA|AIza)[-_]?[A-Za-z0-9._\-]{8,})\b`)
	// Key=value or header: value secrets.
	reKVSecret = regexp.MustCompile(`(?i)\b((?:password|passwd|pwd|secret|client_secret|access_token|refresh_token|auth_token|api[_-]?key|x-api-key|token|private[_-]?key)\s*[:=]\s*['"]?)([^\s'"` + "`" + `&;,]+)`)
	// CLI password/token flags (e.g. --password foo, --token bar).
	reFlagSecret = regexp.MustCompile(`(?i)(--(?:password|passwd|token|api-key|secret|auth)\s+['"]?)([^\s'"` + "`" + `;]+)`)
	// Credentials embedded in URLs / DSNs (scheme://user:pass@host).
	reURLCreds = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)([^/\s@]+)(@)`)
)

// RedactSensitive strips credentials, bearer tokens, API keys, and URL
// passwords before text is sent to push notifications.
func RedactSensitive(text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	out := reAuthHeader.ReplaceAllString(text, "${1}[REDACTED]")
	out = reBearer.ReplaceAllString(out, "${1}[REDACTED]")
	out = reURLCreds.ReplaceAllString(out, "${1}[REDACTED]${3}")
	out = reKVSecret.ReplaceAllString(out, "${1}[REDACTED]")
	out = reFlagSecret.ReplaceAllString(out, "${1}[REDACTED]")
	out = reTokenPrefix.ReplaceAllString(out, "[REDACTED]")
	return out
}
