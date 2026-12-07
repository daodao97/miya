package bot

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var secretLinePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(sk-[A-Za-z0-9_-]{16,}|ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abps]-[A-Za-z0-9-]{16,}|xapp-[0-9]+-[A-Za-z0-9-]{16,}|AIza[0-9A-Za-z_-]{20,})\b`),
	regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|secret[_-]?key|access[_-]?token|bot[_-]?token|password)\s*[:=]\s*['"]?[A-Za-z0-9._-]{16,}`),
}

var datedFactPrefix = regexp.MustCompile(`^[-*]\s*(?:\[\d{4}-\d{2}-\d{2}\]\s*)?`)

// TidyMemoryMarkdown deterministically cleans MEMORY.md: removes accidental
// secret-like lines, deduplicates repeated facts (keeping the latest entry),
// normalizes spacing, and preserves headings and non-duplicate notes.
func TidyMemoryMarkdown(raw string) (string, TidyResult) {
	if strings.TrimSpace(raw) == "" {
		return StarterMemory(), TidyResult{Changed: raw != StarterMemory()}
	}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	type entry struct {
		line string
		key  string
	}
	var parsed []entry
	var res TidyResult

	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if looksLikeSecretLine(trimmed) {
			res.RedactedSecrets++
			continue
		}
		key := ""
		s := strings.TrimSpace(trimmed)
		if strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") {
			body := strings.TrimSpace(datedFactPrefix.ReplaceAllString(s, ""))
			if body != "" {
				key = strings.ToLower(strings.Join(strings.Fields(body), " "))
			}
		}
		parsed = append(parsed, entry{line: trimmed, key: key})
	}

	// Keep the LAST occurrence of each duplicate fact key (newest dated entry wins).
	lastIndex := map[string]int{}
	for i, e := range parsed {
		if e.key != "" {
			lastIndex[e.key] = i
		}
	}

	var out []string
	blankRun := 0
	for i, e := range parsed {
		if e.key != "" && lastIndex[e.key] != i {
			res.RemovedDuplicate++
			continue
		}
		if strings.TrimSpace(e.line) == "" {
			blankRun++
			if blankRun > 1 || len(out) == 0 {
				continue
			}
			out = append(out, "")
			continue
		}
		blankRun = 0
		out = append(out, e.line)
		if e.key != "" {
			res.KeptLines++
		}
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	cleaned := strings.Join(out, "\n") + "\n"
	if strings.TrimSpace(cleaned) == "" {
		cleaned = StarterMemory()
	}
	res.Changed = cleaned != raw
	return cleaned, res
}

func looksLikeSecretLine(line string) bool {
	for _, re := range secretLinePatterns {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

// TidyMemory cleans a bot's MEMORY.md in place (saving an Undo snapshot via
// WriteMemory whenever the content changes) and records the tidy summary.
func (s *Store) TidyMemory(id string) (Detail, TidyResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.indexLocked(id)
	if idx < 0 {
		return Detail{}, TidyResult{}, ErrNotFound
	}
	b := s.bots[idx]
	home := s.HomePath(b)
	rawBytes, err := os.ReadFile(filepath.Join(home, MemoryFileName))
	if err != nil && !os.IsNotExist(err) {
		return Detail{}, TidyResult{}, err
	}
	cleaned, res := TidyMemoryMarkdown(string(rawBytes))
	if res.Changed {
		if err := WriteMemory(home, cleaned); err != nil {
			return Detail{}, TidyResult{}, err
		}
	}
	b.MemoryTidy.LastTidied = s.now().UTC()
	b.MemoryTidy.LastSummary = formatTidySummary(res)
	b.Version++
	b.UpdatedAt = s.now().UTC()
	s.bots[idx] = b
	_ = s.saveLocked()
	files := ReadHomeFiles(home)
	return Detail{
		Bot:          s.viewLocked(b),
		Soul:         files.Soul,
		Memory:       files.Memory,
		MemoryTopics: files.Topics,
		Skills:       files.Skills,
		LookAround:   b.LookAround,
		MemoryTidy:   b.MemoryTidy,
	}, res, nil
}

func formatTidySummary(res TidyResult) string {
	if !res.Changed {
		return "No changes needed"
	}
	var parts []string
	if res.RemovedDuplicate > 0 {
		parts = append(parts, fmt.Sprintf("removed %d duplicate(s)", res.RemovedDuplicate))
	}
	if res.RedactedSecrets > 0 {
		parts = append(parts, fmt.Sprintf("removed %d secret-like line(s)", res.RedactedSecrets))
	}
	if len(parts) == 0 {
		return "Normalized formatting"
	}
	return strings.Join(parts, ", ")
}
