package antigravity

import (
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"miya/internal/chat/model"
)

var testHunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@$`)

// applyUnifiedDiff strictly applies a unified diff produced by diffLines back
// onto oldLines, verifying every hunk coordinate, context line, and deleted
// line along the way.
func applyUnifiedDiff(t *testing.T, oldLines []string, diff string) []string {
	t.Helper()
	if diff == "" {
		return append([]string(nil), oldLines...)
	}
	raw := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	var out []string
	oldPos := 0 // 0-based index into oldLines
	for i := 0; i < len(raw); {
		m := testHunkHeader.FindStringSubmatch(raw[i])
		if m == nil {
			t.Fatalf("expected hunk header at line %d, got %q\nfull diff:\n%s", i, raw[i], diff)
		}
		oldStart, _ := strconv.Atoi(m[1])
		oldCount := 1
		if m[2] != "" {
			oldCount, _ = strconv.Atoi(m[2])
		}
		newStart, _ := strconv.Atoi(m[3])
		newCount := 1
		if m[4] != "" {
			newCount, _ = strconv.Atoi(m[4])
		}

		wantOldIdx := oldStart - 1
		if oldCount == 0 {
			wantOldIdx = oldStart
		}
		if wantOldIdx < oldPos || wantOldIdx > len(oldLines) {
			t.Fatalf("invalid oldStart=%d oldCount=%d at oldPos=%d len=%d", oldStart, oldCount, oldPos, len(oldLines))
		}
		out = append(out, oldLines[oldPos:wantOldIdx]...)
		oldPos = wantOldIdx

		wantNewIdx := newStart - 1
		if newCount == 0 {
			wantNewIdx = newStart
		}
		if len(out) != wantNewIdx {
			t.Fatalf("newStart mismatch: len(out)=%d, want %d (header %q)", len(out), wantNewIdx, raw[i])
		}

		i++
		seenOld, seenNew := 0, 0
		for i < len(raw) && (seenOld < oldCount || seenNew < newCount) {
			line := raw[i]
			if line == "" {
				t.Fatalf("unexpected empty hunk line at %d", i)
			}
			body := line[1:]
			switch line[0] {
			case ' ':
				if oldPos >= len(oldLines) || oldLines[oldPos] != body {
					t.Fatalf("context mismatch at oldPos=%d: got %q", oldPos, body)
				}
				out = append(out, body)
				oldPos++
				seenOld++
				seenNew++
			case '-':
				if oldPos >= len(oldLines) || oldLines[oldPos] != body {
					t.Fatalf("delete mismatch at oldPos=%d: got %q", oldPos, body)
				}
				oldPos++
				seenOld++
			case '+':
				out = append(out, body)
				seenNew++
			default:
				t.Fatalf("unexpected hunk prefix %q at line %d", line, i)
			}
			i++
		}
		if seenOld != oldCount || seenNew != newCount {
			t.Fatalf("hunk count mismatch: seen -%d/+%d, want -%d/+%d", seenOld, seenNew, oldCount, newCount)
		}
	}
	out = append(out, oldLines[oldPos:]...)
	return out
}

func TestDiffLinesLargeFileMinimalHunks(t *testing.T) {
	before := make([]string, 4155)
	for i := range before {
		before[i] = fmt.Sprintf("line %04d: unchanged content", i+1)
	}
	after := append([]string(nil), before...)
	after[120] = "line 0121: payType := PayTypeAlipay"
	after[121] = "line 0122: updated QR prompt"
	after[3400] = "line 3401: second scattered edit"
	after[3401] = "line 3402: updated test assertion"

	oldText := strings.Join(before, "\n") + "\n"
	newText := strings.Join(after, "\n") + "\n"

	diff := diffLines(oldText, newText)
	stats := model.CountDiffLines(diff)
	if stats.Added != 4 || stats.Deleted != 4 {
		t.Fatalf("stats = %+v, want {Added:4 Deleted:4}\ndiff:\n%s", stats, diff)
	}
	if strings.Count(diff, "@@ -") != 2 {
		t.Fatalf("expected 2 separate hunks for distant edits, got:\n%s", diff)
	}
	reconstructed := applyUnifiedDiff(t, before, diff)
	if !slices.Equal(reconstructed, after) {
		t.Fatal("reconstructed lines did not match after")
	}

	// Verify legacy saved full-file "-old/+new" dump upgrades to the exact same +4/-4 diff.
	var legacy strings.Builder
	for _, l := range before {
		legacy.WriteByte('-')
		legacy.WriteString(l)
		legacy.WriteByte('\n')
	}
	for _, l := range after {
		legacy.WriteByte('+')
		legacy.WriteString(l)
		legacy.WriteByte('\n')
	}
	msgs := []model.Message{{
		Role:   "activity",
		Kind:   "tool",
		Status: "completed",
		Presentation: &model.MessagePresentation{
			Format:  "files",
			Changes: []model.PresentedFileChange{{Path: "/repo/app/api/order.go", Diff: legacy.String()}},
		},
	}}
	upgradeLegacySavedDiffs(msgs)
	upgraded := msgs[0].Presentation.Changes[0].Diff
	if upgraded != diff {
		t.Fatalf("upgraded legacy diff mismatch:\ngot:\n%s\nwant:\n%s", upgraded, diff)
	}
}

func TestUnifiedDiffPatchReconstructionProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(20261211))
	vocab := []string{
		"package main",
		"",
		"--- tricky dash prefix",
		"+++ tricky plus prefix",
		"@@ -1,2 +1,2 @@ fake hunk line",
		"func pay() error {",
		"\treturn nil",
		"}",
	}

	for trial := 0; trial < 250; trial++ {
		n := rng.Intn(60)
		before := make([]string, n)
		for i := range before {
			before[i] = vocab[rng.Intn(len(vocab))]
		}
		after := append([]string(nil), before...)
		edits := rng.Intn(10)
		for e := 0; e < edits; e++ {
			switch rng.Intn(3) {
			case 0: // insert
				pos := 0
				if len(after) > 0 {
					pos = rng.Intn(len(after) + 1)
				}
				after = slices.Insert(after, pos, vocab[rng.Intn(len(vocab))])
			case 1: // delete
				if len(after) > 0 {
					pos := rng.Intn(len(after))
					after = slices.Delete(after, pos, pos+1)
				}
			case 2: // replace
				if len(after) > 0 {
					after[rng.Intn(len(after))] = vocab[rng.Intn(len(vocab))]
				}
			}
		}

		var oldStr, newStr string
		if len(before) > 0 {
			oldStr = strings.Join(before, "\n") + "\n"
		}
		if len(after) > 0 {
			newStr = strings.Join(after, "\n") + "\n"
		}

		diff := diffLines(oldStr, newStr)
		if slices.Equal(before, after) {
			if diff != "" {
				t.Fatalf("trial=%d: expected empty diff for equal slices, got:\n%s", trial, diff)
			}
			continue
		}
		got := applyUnifiedDiff(t, before, diff)
		if !slices.Equal(got, after) {
			t.Fatalf("trial=%d: patch reconstruction failed\nbefore=%q\nafter=%q\ngot=%q\ndiff:\n%s", trial, before, after, got, diff)
		}
		stats := model.CountDiffLines(diff)
		if stats.Added-stats.Deleted != len(after)-len(before) {
			t.Fatalf("trial=%d: line delta conservation violated: +%d -%d vs len %d -> %d\ndiff:\n%s",
				trial, stats.Added, stats.Deleted, len(before), len(after), diff)
		}
	}

	// Fallback path when edit distance exceeds maxMyersEditDist (with shared prefix/suffix).
	bigBefore := make([]string, 1300)
	bigAfter := make([]string, 1300)
	for i := range bigBefore {
		if i < 100 || i >= 1200 {
			bigBefore[i] = fmt.Sprintf("ctx-%d", i)
			bigAfter[i] = bigBefore[i]
		} else {
			bigBefore[i] = fmt.Sprintf("old-%d", i)
			bigAfter[i] = fmt.Sprintf("new-%d", i)
		}
	}
	bigDiff := unifiedDiffLines(bigBefore, bigAfter)
	if got := applyUnifiedDiff(t, bigBefore, bigDiff); !slices.Equal(got, bigAfter) {
		t.Fatal("fallback large-distance patch reconstruction failed")
	}
	if s := model.CountDiffLines(bigDiff); s.Added != 1100 || s.Deleted != 1100 {
		t.Fatalf("fallback stats = %+v, want +1100/-1100", s)
	}
}
