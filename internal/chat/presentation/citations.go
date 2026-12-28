package presentation

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

const codexFileCitationName = "codex-file-citation"

// FileCitation is a structured file reference emitted by Codex as a
// `:codex-file-citation{...}` or `::codex-file-citation{...}` Markdown directive.
type FileCitation struct {
	Path         string
	Label        string
	ArtifactKind string
	Purpose      string
	LineRange    string
}

var citationStartLine = regexp.MustCompile(`^(?:[Ll])?([0-9]+)(?:\s*[-–—:]\s*(?:[Ll])?([0-9]+))?$`)

// DisplayName returns the human-facing filename or explicit label.
func (c FileCitation) DisplayName() string {
	if label := strings.TrimSpace(c.Label); label != "" {
		return label
	}
	return citationBaseName(c.Path)
}

// InlineLabel returns the link text for an inline citation.
func (c FileCitation) InlineLabel() string {
	name := c.DisplayName()
	if r := strings.TrimSpace(c.LineRange); r != "" {
		return name + " (" + r + ")"
	}
	return name
}

// StartLine returns the starting line number from LineRange, if any.
func (c FileCitation) StartLine() string {
	r := strings.TrimSpace(c.LineRange)
	if r == "" {
		return ""
	}
	if m := citationStartLine.FindStringSubmatch(r); len(m) > 1 {
		return m[1]
	}
	return ""
}

// LinkDest encodes Path into a safe Markdown link destination understood by
// LocalFileLink and RemoteFileLink (handling spaces, CJK, #, %, and parens).
func (c FileCitation) LinkDest() string {
	raw := strings.TrimSpace(c.Path)
	if raw == "" {
		return ""
	}
	var dest string
	switch {
	case strings.HasPrefix(raw, "file://"):
		dest = raw
	case driveFilePath(raw):
		dest = (&url.URL{Scheme: "file", Path: "/" + strings.ReplaceAll(raw, "\\", "/")}).String()
	case strings.HasPrefix(raw, "/"):
		dest = (&url.URL{Scheme: "file", Path: raw}).String()
	default:
		dest = (&url.URL{Path: strings.ReplaceAll(raw, "\\", "/")}).EscapedPath()
	}
	// Escape parentheses so CommonMark inline link syntax [text](dest) never
	// terminates early on paths like "report (final).xlsx".
	dest = strings.ReplaceAll(dest, "(", "%28")
	dest = strings.ReplaceAll(dest, ")", "%29")
	if line := c.StartLine(); line != "" {
		dest += ":" + line
	}
	return dest
}

// Extension returns an uppercase short file extension without dot (e.g. "XLSX").
func (c FileCitation) Extension() string {
	base := citationBaseName(c.Path)
	ext := strings.TrimPrefix(path.Ext(base), ".")
	if ext == "" || len(ext) > 8 {
		return ""
	}
	return strings.ToUpper(ext)
}

// ShortDir returns up to the last two parent directory segments of Path,
// keeping file cards free of noisy home-directory prefixes.
func (c FileCitation) ShortDir() string {
	norm := strings.ReplaceAll(strings.TrimSpace(c.Path), "\\", "/")
	dir := path.Dir(norm)
	if dir == "." || dir == "/" || dir == "" {
		return ""
	}
	if driveFilePath(norm) && len(dir) <= 3 {
		return ""
	}
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	return strings.Join(parts, "/")
}

// MetaSummary formats a compact single-line metadata summary (extension or kind,
// optional line range, and short parent folder) for file cards.
func (c FileCitation) MetaSummary() string {
	var parts []string
	if ext := c.Extension(); ext != "" {
		parts = append(parts, ext)
	} else if kind := strings.TrimSpace(c.ArtifactKind); kind != "" {
		parts = append(parts, strings.ToUpper(kind))
	}
	if r := strings.TrimSpace(c.LineRange); r != "" {
		parts = append(parts, r)
	}
	if dir := c.ShortDir(); dir != "" {
		parts = append(parts, dir)
	}
	return strings.Join(parts, " · ")
}

// IconName maps the citation's artifact kind or file extension to a Tabler
// icon name bundled in internal/widgets/assets/icons/.
func (c FileCitation) IconName() string {
	ext := strings.ToLower(path.Ext(citationBaseName(c.Path)))
	switch strings.ToLower(strings.TrimSpace(c.ArtifactKind)) {
	case "workbook", "spreadsheet", "dataset", "table", "chart":
		return "chart-bar"
	case "image", "photo", "figure", "diagram":
		return "photo"
	case "code", "source", "script", "patch", "diff":
		return "code"
	case "archive", "bundle", "package":
		return "archive"
	case "document", "presentation", "pdf", "report", "slides", "markdown":
		return "file-text"
	}
	switch ext {
	case ".xlsx", ".xls", ".xlsm", ".xlsb", ".ods", ".csv", ".tsv", ".numbers", ".parquet":
		return "chart-bar"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".heic", ".ico":
		return "photo"
	case ".go", ".py", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".rs", ".swift",
		".c", ".h", ".m", ".mm", ".cc", ".cpp", ".hpp", ".java", ".kt", ".rb", ".php",
		".sh", ".bash", ".zsh", ".sql", ".json", ".yaml", ".yml", ".toml", ".xml", ".html", ".htm", ".css", ".scss":
		return "code"
	case ".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar", ".dmg", ".pkg":
		return "archive"
	case ".pdf", ".doc", ".docx", ".pages", ".ppt", ".pptx", ".key", ".md", ".markdown", ".txt", ".rtf", ".odt", ".odp":
		return "file-text"
	default:
		return "file"
	}
}

func citationBaseName(raw string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	norm = strings.TrimRight(norm, "/")
	if norm == "" {
		return ""
	}
	base := path.Base(norm)
	if base == "." || base == "/" {
		return norm
	}
	return base
}

// ParseStandaloneCitations parses a Markdown paragraph block that consists
// exclusively of one or more `:codex-file-citation{...}` directives separated
// by whitespace or line breaks.
func ParseStandaloneCitations(blockText string) ([]FileCitation, bool) {
	if !strings.Contains(blockText, codexFileCitationName) {
		return nil, false
	}
	var out []FileCitation
	i := 0
	n := len(blockText)
	for {
		for i < n && isCitationSpace(blockText[i]) {
			i++
		}
		if i >= n {
			break
		}
		cit, next, ok := parseCitationDirective(blockText, i)
		if !ok {
			return nil, false
		}
		out = append(out, cit)
		i = next
	}
	return out, len(out) > 0
}

// HasTrailingCitationDirective reports whether the last non-empty line of src
// is a standalone `:codex-file-citation{...}` directive (so trailing inline
// UI controls like the translate button should start on a new paragraph).
func HasTrailingCitationDirective(src string) bool {
	trimmed := strings.TrimRight(src, " \t\r\n")
	if !strings.Contains(trimmed, codexFileCitationName) {
		return false
	}
	// Check the trailing paragraph (after the last blank line).
	paraStart := 0
	for i := len(trimmed) - 1; i > 0; i-- {
		if trimmed[i] == '\n' && trimmed[i-1] == '\n' {
			paraStart = i + 1
			break
		}
	}
	if _, ok := ParseStandaloneCitations(trimmed[paraStart:]); ok {
		return true
	}
	lastLine := trimmed[strings.LastIndexByte(trimmed, '\n')+1:]
	_, ok := ParseStandaloneCitations(lastLine)
	return ok
}

// FormatCitations prepares assistant Markdown containing `:codex-file-citation`
// directives for rendering:
//   - Fenced code blocks and inline code spans are preserved verbatim.
//   - Top-level standalone citation lines stay as raw directives in their own
//     paragraph so the Markdown Block hook renders them as native file cards.
//   - Inline citations (within prose, lists, blockquotes, headings, or tables)
//     are rewritten to standard clickable Markdown file links.
//   - When streaming is true, an incomplete trailing `:codex-file-citation{...`
//     directive is suppressed until closed so raw markup does not flash.
func FormatCitations(src string, streaming bool) string {
	return formatCitations(src, streaming, true)
}

// FormatCitationsForCopy rewrites all `:codex-file-citation` directives
// (standalone and inline, outside code) to readable Markdown links for
// clipboard copy.
func FormatCitationsForCopy(src string) string {
	return formatCitations(src, false, false)
}

func formatCitations(src string, streaming, preserveStandalone bool) string {
	if !strings.Contains(src, codexFileCitationName) {
		return src
	}

	lines := splitLinesKeepNewline(src)
	var out strings.Builder
	out.Grow(len(src))

	var fenceChar byte
	var fenceLen int
	prevKind := 0 // 0=start/blank, 1=normal, 2=standalone-citation

	for idx := 0; idx < len(lines); idx++ {
		line := lines[idx]
		rawNoNL, nl := trimLineEnding(line)

		if fenceChar != 0 {
			out.WriteString(line)
			if isClosingFence(rawNoNL, fenceChar, fenceLen) {
				fenceChar, fenceLen = 0, 0
			}
			prevKind = 1
			continue
		}
		if fc, fl := openingFence(rawNoNL); fc != 0 {
			fenceChar, fenceLen = fc, fl
			out.WriteString(line)
			prevKind = 1
			continue
		}

		if strings.TrimSpace(rawNoNL) == "" {
			out.WriteString(line)
			prevKind = 0
			continue
		}

		// Try matching a top-level standalone citation (single-line or wrapped
		// across consecutive non-blank lines inside `{...}`).
		if isTopLevelCitationLine(rawNoNL) {
			if cits, endIdx, trailingNL, ok := consumeStandaloneCitationLines(lines, idx); ok {
				if preserveStandalone {
					if prevKind == 1 {
						out.WriteByte('\n')
					}
					for k := idx; k <= endIdx; k++ {
						out.WriteString(lines[k])
					}
					prevKind = 2
				} else {
					for ci, cit := range cits {
						if ci > 0 {
							out.WriteByte('\n')
						}
						out.WriteString(citationMarkdownLink(cit))
					}
					out.WriteString(trailingNL)
					prevKind = 1
				}
				idx = endIdx
				continue
			}
			// If streaming and an incomplete directive starts on this top-level
			// line and runs to the end of src, suppress it until closed.
			if streaming && isIncompleteTrailingDirectiveLines(lines, idx) {
				break
			}
		}

		if preserveStandalone && prevKind == 2 {
			out.WriteByte('\n')
		}

		isLastLine := idx == len(lines)-1
		rewritten := rewriteInlineCitations(rawNoNL, streaming && isLastLine)
		out.WriteString(rewritten)
		out.WriteString(nl)
		prevKind = 1
	}

	return out.String()
}

func consumeStandaloneCitationLines(lines []string, start int) ([]FileCitation, int, string, bool) {
	var buf strings.Builder
	for end := start; end < len(lines); end++ {
		raw, nl := trimLineEnding(lines[end])
		if strings.TrimSpace(raw) == "" {
			return nil, 0, "", false
		}
		if end > start {
			buf.WriteByte('\n')
		}
		buf.WriteString(raw)
		if cits, ok := ParseStandaloneCitations(buf.String()); ok {
			return cits, end, nl, true
		}
		// Only keep accumulating lines when inside an unclosed `{...}` attribute block.
		if !hasUnclosedDirectiveBrace(buf.String()) {
			return nil, 0, "", false
		}
	}
	return nil, 0, "", false
}

func isIncompleteTrailingDirectiveLines(lines []string, start int) bool {
	var buf strings.Builder
	for i := start; i < len(lines); i++ {
		raw, _ := trimLineEnding(lines[i])
		if strings.TrimSpace(raw) == "" {
			return false
		}
		if i > start {
			buf.WriteByte('\n')
		}
		buf.WriteString(raw)
	}
	s := strings.TrimSpace(buf.String())
	return isIncompleteDirectivePrefix(s)
}

func isIncompleteDirectivePrefix(s string) bool {
	s = strings.TrimLeft(s, " \t")
	if !strings.HasPrefix(s, ":") {
		return false
	}
	colons := 0
	for colons < len(s) && colons < 3 && s[colons] == ':' {
		colons++
	}
	rest := s[colons:]
	if !strings.HasPrefix(rest, codexFileCitationName) {
		return false
	}
	after := rest[len(codexFileCitationName):]
	if after == "" {
		return true
	}
	if after[0] == '[' || after[0] == '{' {
		// Make sure it didn't already fail to parse after a complete `}`.
		return !strings.Contains(after, "}")
	}
	return false
}

func hasUnclosedDirectiveBrace(s string) bool {
	trimmed := strings.TrimSpace(s)
	colons := 0
	for colons < len(trimmed) && colons < 3 && trimmed[colons] == ':' {
		colons++
	}
	if colons == 0 || !strings.HasPrefix(trimmed[colons:], codexFileCitationName) {
		return false
	}
	after := trimmed[colons+len(codexFileCitationName):]
	openBrace := strings.IndexByte(after, '{')
	if openBrace < 0 {
		return false
	}
	return !strings.Contains(after[openBrace+1:], "}")
}

func isTopLevelCitationLine(raw string) bool {
	// Up to 3 leading spaces are allowed for a normal Markdown paragraph.
	i := 0
	for i < len(raw) && i < 3 && raw[i] == ' ' {
		i++
	}
	if i >= len(raw) || raw[i] != ':' {
		return false
	}
	colons := 0
	for i+colons < len(raw) && colons < 3 && raw[i+colons] == ':' {
		colons++
	}
	return strings.HasPrefix(raw[i+colons:], codexFileCitationName)
}

func rewriteInlineCitations(line string, streamingEnd bool) string {
	if !strings.Contains(line, codexFileCitationName) {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	n := len(line)
	i := 0
	for i < n {
		// Preserve inline code spans verbatim.
		if line[i] == '`' {
			ticks := 0
			for i+ticks < n && line[i+ticks] == '`' {
				ticks++
			}
			closePos := findClosingBackticks(line, i+ticks, ticks)
			if closePos >= 0 {
				b.WriteString(line[i : closePos+ticks])
				i = closePos + ticks
				continue
			}
			b.WriteString(line[i : i+ticks])
			i += ticks
			continue
		}
		if line[i] == ':' && validDirectiveBoundary(line, i) {
			if cit, next, ok := parseCitationDirective(line, i); ok {
				b.WriteString(citationMarkdownLink(cit))
				i = next
				continue
			}
			if streamingEnd && isIncompleteDirectivePrefix(line[i:]) {
				break
			}
		}
		b.WriteByte(line[i])
		i++
	}
	return b.String()
}

func citationMarkdownLink(c FileCitation) string {
	return "[" + escapeMarkdownLinkLabel(c.InlineLabel()) + "](" + c.LinkDest() + ")"
}

func escapeMarkdownLinkLabel(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `[`, `\[`)
	s = strings.ReplaceAll(s, `]`, `\]`)
	return s
}

func findClosingBackticks(s string, start, count int) int {
	n := len(s)
	for i := start; i < n; {
		if s[i] != '`' {
			i++
			continue
		}
		run := 0
		for i+run < n && s[i+run] == '`' {
			run++
		}
		if run == count {
			return i
		}
		i += run
	}
	return -1
}

func validDirectiveBoundary(s string, pos int) bool {
	if pos == 0 {
		return true
	}
	prev := s[pos-1]
	if prev == ':' || prev == '/' || prev == '\\' {
		return false
	}
	if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') {
		return false
	}
	return true
}

func parseCitationDirective(src string, pos int) (FileCitation, int, bool) {
	n := len(src)
	if pos >= n || src[pos] != ':' || !validDirectiveBoundary(src, pos) {
		return FileCitation{}, 0, false
	}
	i := pos
	colons := 0
	for i < n && colons < 3 && src[i] == ':' {
		i++
		colons++
	}
	if colons == 0 || !strings.HasPrefix(src[i:], codexFileCitationName) {
		return FileCitation{}, 0, false
	}
	i += len(codexFileCitationName)

	var cit FileCitation
	// Optional [label]
	if i < n && src[i] == '[' {
		i++
		var label strings.Builder
		closed := false
		for i < n {
			ch := src[i]
			if ch == '\n' || ch == '\r' {
				return FileCitation{}, 0, false
			}
			if ch == '\\' && i+1 < n {
				label.WriteByte(src[i+1])
				i += 2
				continue
			}
			if ch == ']' {
				i++
				closed = true
				break
			}
			label.WriteByte(ch)
			i++
		}
		if !closed {
			return FileCitation{}, 0, false
		}
		cit.Label = strings.TrimSpace(label.String())
	}

	if i >= n || src[i] != '{' {
		return FileCitation{}, 0, false
	}
	i++ // consume '{'

	var startLine, endLine string
	var attrLabel, attrTitle string
	for {
		// Skip whitespace; reject blank lines inside `{...}`.
		newlines := 0
		for i < n && isCitationSpace(src[i]) {
			if src[i] == '\n' {
				newlines++
				if newlines >= 2 {
					return FileCitation{}, 0, false
				}
			}
			i++
		}
		if i >= n {
			return FileCitation{}, 0, false
		}
		if src[i] == '}' {
			i++
			break
		}
		keyStart := i
		for i < n && isAttrKeyChar(src[i]) {
			i++
		}
		if i == keyStart || i >= n || src[i] != '=' {
			return FileCitation{}, 0, false
		}
		key := strings.ToLower(src[keyStart:i])
		i++ // consume '='
		if i >= n {
			return FileCitation{}, 0, false
		}
		var val string
		if src[i] == '"' || src[i] == '\'' {
			quote := src[i]
			i++
			var vb strings.Builder
			closed := false
			for i < n {
				ch := src[i]
				if ch == '\n' && i+1 < n && src[i+1] == '\n' {
					return FileCitation{}, 0, false
				}
				if ch == '\\' && i+1 < n && (src[i+1] == quote || src[i+1] == '\\') {
					vb.WriteByte(src[i+1])
					i += 2
					continue
				}
				if ch == quote {
					i++
					closed = true
					break
				}
				vb.WriteByte(ch)
				i++
			}
			if !closed {
				return FileCitation{}, 0, false
			}
			val = vb.String()
		} else {
			valStart := i
			for i < n && !isCitationSpace(src[i]) && src[i] != '}' {
				i++
			}
			val = src[valStart:i]
		}
		switch key {
		case "path":
			cit.Path = strings.TrimSpace(val)
		case "label":
			attrLabel = strings.TrimSpace(val)
		case "title":
			attrTitle = strings.TrimSpace(val)
		case "artifact_kind", "artifactkind", "kind":
			cit.ArtifactKind = strings.TrimSpace(val)
		case "purpose":
			cit.Purpose = strings.TrimSpace(val)
		case "line_range", "linerange":
			cit.LineRange = strings.TrimSpace(val)
		case "line_range_start", "start_line", "line":
			startLine = strings.TrimSpace(val)
		case "line_range_end", "end_line":
			endLine = strings.TrimSpace(val)
		}
	}

	if cit.Path == "" {
		return FileCitation{}, 0, false
	}
	if cit.Label == "" {
		if attrLabel != "" {
			cit.Label = attrLabel
		} else if attrTitle != "" {
			cit.Label = attrTitle
		}
	}
	if cit.LineRange == "" && startLine != "" {
		s := strings.TrimPrefix(strings.TrimPrefix(startLine, "L"), "l")
		e := strings.TrimPrefix(strings.TrimPrefix(endLine, "L"), "l")
		if e != "" && e != s {
			cit.LineRange = "L" + s + "-L" + e
		} else {
			cit.LineRange = "L" + s
		}
	}
	return cit, i, true
}

func isCitationSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func isAttrKeyChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func splitLinesKeepNewline(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func trimLineEnding(line string) (string, string) {
	if strings.HasSuffix(line, "\r\n") {
		return line[:len(line)-2], "\r\n"
	}
	if strings.HasSuffix(line, "\n") {
		return line[:len(line)-1], "\n"
	}
	return line, ""
}

func openingFence(line string) (byte, int) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0
	}
	ch := line[i]
	count := 0
	for i < len(line) && line[i] == ch {
		i++
		count++
	}
	if count < 3 {
		return 0, 0
	}
	// Backtick info strings cannot contain backticks.
	if ch == '`' && strings.ContainsRune(line[i:], '`') {
		return 0, 0
	}
	return ch, count
}

func isClosingFence(line string, ch byte, minLen int) bool {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	count := 0
	for i < len(line) && line[i] == ch {
		i++
		count++
	}
	if count < minLen {
		return false
	}
	return strings.Trim(line[i:], " \t") == ""
}
