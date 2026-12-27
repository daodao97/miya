package bot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"miya/internal/fsutil"
)

const (
	RulesFileName = "RULES.md"
	MaxRulesBytes = 32 << 10
	MaxRulesCount = 40
	MaxRuleRunes  = 400
)

// ReadRules reads a bot's standing rules from RULES.md as clean single-line items.
func ReadRules(folder string) []string {
	raw, err := os.ReadFile(filepath.Join(folder, RulesFileName))
	if err != nil {
		return nil
	}
	return ParseRules(string(raw))
}

// ParseRules extracts standing rule bullets from RULES.md text.
func ParseRules(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "<!--") {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "- ")
		trimmed = strings.TrimPrefix(trimmed, "* ")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(strings.Join(strings.Fields(trimmed), " "))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, trimmed)
		if len(out) >= MaxRulesCount {
			break
		}
	}
	return out
}

// WriteRules atomically writes a bot's standing rules to RULES.md.
func WriteRules(folder string, rules []string) error {
	cleaned := make([]string, 0, len(rules))
	seen := map[string]bool{}
	for _, r := range rules {
		r = cleanRule(r)
		if r == "" {
			continue
		}
		if utf8.RuneCountInString(r) > MaxRuleRunes {
			return fmt.Errorf("Standing rule exceeds %d characters", MaxRuleRunes)
		}
		key := strings.ToLower(strings.Join(strings.Fields(r), " "))
		if seen[key] {
			continue
		}
		seen[key] = true
		cleaned = append(cleaned, r)
		if len(cleaned) >= MaxRulesCount {
			break
		}
	}
	var b strings.Builder
	b.WriteString("# Standing rules\n\n")
	for _, r := range cleaned {
		b.WriteString("- ")
		b.WriteString(r)
		b.WriteByte('\n')
	}
	content := b.String()
	if len(content) > MaxRulesBytes {
		return fmt.Errorf("RULES.md exceeds maximum size (%d bytes)", MaxRulesBytes)
	}
	return fsutil.WritePrivateFile(filepath.Join(folder, RulesFileName), []byte(content))
}

// AddRule adds a standing preference rule to RULES.md (deduplicated).
// Returns the updated rule list and whether a new rule was added.
func AddRule(folder, rule string) ([]string, bool, error) {
	rule = cleanRule(rule)
	if rule == "" {
		return nil, false, errors.New("Rule text must not be empty")
	}
	if utf8.RuneCountInString(rule) > MaxRuleRunes {
		return nil, false, fmt.Errorf("Standing rule exceeds %d characters", MaxRuleRunes)
	}
	cur := ReadRules(folder)
	needle := strings.ToLower(strings.Join(strings.Fields(rule), " "))
	for _, existing := range cur {
		if strings.ToLower(strings.Join(strings.Fields(existing), " ")) == needle {
			return cur, false, nil
		}
	}
	if len(cur) >= MaxRulesCount {
		return nil, false, fmt.Errorf("Standing rules limit (%d) reached; remove an old rule first", MaxRulesCount)
	}
	next := append(cur, rule)
	if err := WriteRules(folder, next); err != nil {
		return nil, false, err
	}
	return next, true, nil
}

// RemoveRule removes a standing rule matching selector (either a 1-based rule
// number like "1" or "#2", or a case-insensitive substring match).
func RemoveRule(folder, selector string) ([]string, string, bool, error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return nil, "", false, errors.New("Rule selector is required")
	}
	cur := ReadRules(folder)
	if len(cur) == 0 {
		return nil, "", false, nil
	}
	idxStr := strings.TrimPrefix(selector, "#")
	if n, err := strconv.Atoi(idxStr); err == nil && n >= 1 && n <= len(cur) {
		removed := cur[n-1]
		next := append(append([]string(nil), cur[:n-1]...), cur[n:]...)
		if err := WriteRules(folder, next); err != nil {
			return nil, "", false, err
		}
		return next, removed, true, nil
	}
	needle := strings.ToLower(strings.Join(strings.Fields(selector), " "))
	for i, existing := range cur {
		if strings.Contains(strings.ToLower(strings.Join(strings.Fields(existing), " ")), needle) {
			next := append(append([]string(nil), cur[:i]...), cur[i+1:]...)
			if err := WriteRules(folder, next); err != nil {
				return nil, "", false, err
			}
			return next, existing, true, nil
		}
	}
	return cur, "", false, nil
}

func cleanRule(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", " "), "\n", " "))
	s = strings.TrimPrefix(s, "- ")
	s = strings.TrimPrefix(s, "* ")
	return strings.TrimSpace(s)
}
