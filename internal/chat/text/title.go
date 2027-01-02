package text

import (
	"path"
	"regexp"
	"strings"

	"miya/internal/chat/model"
	"miya/internal/memory"
	"miya/internal/textutil"
)

var commandTitleParts = regexp.MustCompile(`(?s)<command-(message|name|args)>(.*?)</command-(?:message|name|args)>`)

// Claude's native transcript wraps slash commands in protocol tags. Use the
// invocation as the title, without changing the stored prompt.
func PromptTitle(text string) string {
	return ClippedTitle(CleanDisplayTitle(CommandText(ReferenceTitle(memory.StripContextPreview(text)))))
}

// CleanDisplayTitle formats a raw conversation title or prompt preview into a
// scannable, human-readable sidebar/header label without mutating stored data.
// Raw leading absolute paths (e.g. "/Users/alice/work/repo/pkg/foo.go fix bug")
// become concise tail paths ("pkg/foo.go · fix bug"), and stray Markdown
// heading/emphasis markers are stripped.
func CleanDisplayTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Collapse to first non-empty line when raw contains multi-line dumps.
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			s = trimmed
			break
		}
	}
	for strings.HasPrefix(s, "#") {
		s = strings.TrimSpace(strings.TrimLeft(s, "#"))
	}
	s = strings.NewReplacer("**", "", "__", "", "`", "").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}

	// Shorten leading absolute filesystem paths (e.g. /Users/..., /home/..., /var/..., ~/...).
	fields := strings.Fields(s)
	if len(fields) > 0 && isLongAbsPathToken(fields[0]) {
		short := shortAbsPathLabel(fields[0])
		rest := strings.TrimSpace(strings.Join(fields[1:], " "))
		if rest != "" {
			s = short + " · " + rest
		} else {
			s = short
		}
	}
	return s
}

func isLongAbsPathToken(tok string) bool {
	if len(tok) < 16 {
		return false
	}
	clean := strings.Trim(tok, `"'()[]<>.,;:`)
	if strings.HasPrefix(clean, "http://") || strings.HasPrefix(clean, "https://") {
		return false
	}
	if !(strings.HasPrefix(clean, "/Users/") ||
		strings.HasPrefix(clean, "/home/") ||
		strings.HasPrefix(clean, "/private/") ||
		strings.HasPrefix(clean, "/var/") ||
		strings.HasPrefix(clean, "/tmp/") ||
		strings.HasPrefix(clean, "/opt/") ||
		strings.HasPrefix(clean, "~/")) {
		return false
	}
	return strings.Count(clean, "/") >= 3
}

func shortAbsPathLabel(tok string) string {
	clean := strings.Trim(tok, `"'()[]<>.,;:`)
	clean = strings.TrimRight(clean, "/")
	clean = strings.TrimSuffix(clean, "...")
	clean = strings.TrimSuffix(clean, "…")
	clean = strings.TrimRight(clean, "/")
	base := path.Base(clean)
	dir := path.Base(path.Dir(clean))
	if dir != "" && dir != "." && dir != "/" && base != "" && base != "." {
		return dir + "/" + base
	}
	if base != "" && base != "." {
		return base
	}
	return clean
}

// Normalize only a leading native command envelope. Literal XML examples in
// prose or code remain untouched, and command arguments keep their full length.
func CommandText(text string) string {
	if !strings.HasPrefix(strings.TrimSpace(text), "<command-") {
		return text
	}
	parts := commandTitleParts.FindAllStringSubmatch(text, -1)
	if len(parts) == 0 {
		return text
	}
	var message, name, args string
	for _, part := range parts {
		switch part[1] {
		case "message":
			message = strings.TrimSpace(part[2])
		case "name":
			name = strings.TrimSpace(part[2])
		case "args":
			args = strings.TrimSpace(part[2])
		}
	}
	name = textutil.FirstNonEmpty(name, message)
	if name != "" && !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	rest := strings.TrimSpace(commandTitleParts.ReplaceAllString(text, ""))
	var invocation []string
	for _, part := range []string{name, args, rest} {
		if part != "" {
			invocation = append(invocation, part)
		}
	}
	return strings.Join(invocation, " ")
}

// Leading conversation references provide context; the request following
// them is a better preview. Reference-only requests fall back to their
// readable labels. Preserve the original prompt and never resolve a link.
func ReferenceTitle(text string) string {
	text, _ = model.SplitReferenceContext(text)
	mentions := model.ThreadMentions(text)
	if len(mentions) == 0 {
		return text
	}
	leadingEnd := 0
	for _, mention := range mentions {
		if strings.Trim(text[leadingEnd:mention.Start], " \t\r\n,，、;；") != "" {
			break
		}
		leadingEnd = mention.End
	}
	if request := strings.TrimLeft(text[leadingEnd:], " \t\r\n,，、;；：:"); leadingEnd > 0 && request != "" {
		text = request
		mentions = model.ThreadMentions(text)
	}
	var title strings.Builder
	end := 0
	for _, mention := range mentions {
		title.WriteString(text[end:mention.Start])
		title.WriteString(textutil.FirstNonEmpty(strings.TrimSpace(mention.Title), "Referenced conversation"))
		end = mention.End
	}
	title.WriteString(text[end:])
	return title.String()
}
