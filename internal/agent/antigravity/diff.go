package antigravity

import (
	"slices"
	"strconv"
	"strings"

	"miya/internal/chat/model"
)

const (
	diffContextLines    = 3
	maxMyersEditDist    = 1024
)

type diffOpKind uint8

const (
	diffEqual diffOpKind = iota
	diffDelete
	diffInsert
)

type diffOp struct {
	kind diffOpKind
	line string
}

// diffLines computes a unified diff (with hunk headers and surrounding context)
// between two full-file snapshots reported by ACP tool_call diff blocks.
func diffLines(old, current string) string {
	if old == current {
		return ""
	}
	return unifiedDiffLines(splitDiffLines(old), splitDiffLines(current))
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func unifiedDiffLines(before, after []string) string {
	if slices.Equal(before, after) {
		return ""
	}
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(before)-prefix && suffix < len(after)-prefix &&
		before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}

	leadCtx := min(prefix, diffContextLines)
	trailCtx := min(suffix, diffContextLines)
	midOld := before[prefix : len(before)-suffix]
	midNew := after[prefix : len(after)-suffix]
	midOps := myersDiffOps(midOld, midNew)

	ops := make([]diffOp, 0, leadCtx+len(midOps)+trailCtx)
	for i := prefix - leadCtx; i < prefix; i++ {
		ops = append(ops, diffOp{kind: diffEqual, line: before[i]})
	}
	ops = append(ops, midOps...)
	for i := len(before) - suffix; i < len(before)-suffix+trailCtx; i++ {
		ops = append(ops, diffOp{kind: diffEqual, line: before[i]})
	}

	// Precompute the old/new 0-based line index before each op in ops.
	base := prefix - leadCtx
	oldPos := make([]int, len(ops)+1)
	newPos := make([]int, len(ops)+1)
	oldPos[0], newPos[0] = base, base
	for i, op := range ops {
		oldPos[i+1], newPos[i+1] = oldPos[i], newPos[i]
		if op.kind != diffInsert {
			oldPos[i+1]++
		}
		if op.kind != diffDelete {
			newPos[i+1]++
		}
	}

	type span struct{ start, end int }
	var changes []span
	for i := 0; i < len(ops); {
		if ops[i].kind == diffEqual {
			i++
			continue
		}
		j := i + 1
		for j < len(ops) && ops[j].kind != diffEqual {
			j++
		}
		changes = append(changes, span{start: i, end: j})
		i = j
	}
	if len(changes) == 0 {
		return ""
	}

	var out strings.Builder
	for idx := 0; idx < len(changes); {
		hunkStart := max(0, changes[idx].start-diffContextLines)
		hunkEnd := min(len(ops), changes[idx].end+diffContextLines)
		for idx+1 < len(changes) && changes[idx+1].start-changes[idx].end <= 2*diffContextLines {
			idx++
			hunkEnd = min(len(ops), changes[idx].end+diffContextLines)
		}
		idx++

		oldCount := oldPos[hunkEnd] - oldPos[hunkStart]
		newCount := newPos[hunkEnd] - newPos[hunkStart]
		oldStart := oldPos[hunkStart] + 1
		if oldCount == 0 {
			oldStart = oldPos[hunkStart]
		}
		newStart := newPos[hunkStart] + 1
		if newCount == 0 {
			newStart = newPos[hunkStart]
		}

		writeHunkHeader(&out, oldStart, oldCount, newStart, newCount)
		for _, op := range ops[hunkStart:hunkEnd] {
			switch op.kind {
			case diffEqual:
				out.WriteByte(' ')
			case diffDelete:
				out.WriteByte('-')
			case diffInsert:
				out.WriteByte('+')
			}
			out.WriteString(op.line)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func writeHunkHeader(out *strings.Builder, oldStart, oldCount, newStart, newCount int) {
	out.WriteString("@@ -")
	out.WriteString(strconv.Itoa(oldStart))
	if oldCount != 1 {
		out.WriteByte(',')
		out.WriteString(strconv.Itoa(oldCount))
	}
	out.WriteString(" +")
	out.WriteString(strconv.Itoa(newStart))
	if newCount != 1 {
		out.WriteByte(',')
		out.WriteString(strconv.Itoa(newCount))
	}
	out.WriteString(" @@\n")
}

func myersDiffOps(a, b []string) []diffOp {
	n, m := len(a), len(b)
	if n == 0 {
		ops := make([]diffOp, m)
		for i, line := range b {
			ops[i] = diffOp{kind: diffInsert, line: line}
		}
		return ops
	}
	if m == 0 {
		ops := make([]diffOp, n)
		for i, line := range a {
			ops[i] = diffOp{kind: diffDelete, line: line}
		}
		return ops
	}

	maxD := min(n+m, maxMyersEditDist)
	offset := maxD + 1
	v := make([]int, 2*maxD+3)
	trace := make([][]int, 0, min(maxD+1, 64))
	reached := -1

	for d := 0; d <= maxD; d++ {
		row := make([]int, d+1)
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[k-1+offset] < v[k+1+offset]) {
				x = v[k+1+offset]
			} else {
				x = v[k-1+offset] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[k+offset] = x
			row[(k+d)/2] = x
			if x >= n && y >= m {
				reached = d
				break
			}
		}
		trace = append(trace, row)
		if reached >= 0 {
			break
		}
	}

	if reached < 0 {
		ops := make([]diffOp, 0, n+m)
		for _, line := range a {
			ops = append(ops, diffOp{kind: diffDelete, line: line})
		}
		for _, line := range b {
			ops = append(ops, diffOp{kind: diffInsert, line: line})
		}
		return ops
	}

	var rev []diffOp
	x, y := n, m
	for d := reached; d > 0; d-- {
		prev := trace[d-1]
		getPrev := func(k int) int { return prev[(k+(d-1))/2] }
		k := x - y
		var prevK int
		if k == -d || (k != d && getPrev(k-1) < getPrev(k+1)) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := getPrev(prevK)
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			x--
			y--
			rev = append(rev, diffOp{kind: diffEqual, line: a[x]})
		}
		if prevK == k+1 {
			y--
			rev = append(rev, diffOp{kind: diffInsert, line: b[y]})
		} else {
			x--
			rev = append(rev, diffOp{kind: diffDelete, line: a[x]})
		}
	}
	for x > 0 && y > 0 {
		x--
		y--
		rev = append(rev, diffOp{kind: diffEqual, line: a[x]})
	}
	slices.Reverse(rev)
	return rev
}

// upgradeLegacySavedDiffs converts pre-hunk saved full-file "-old/+new" dumps
// in cached Antigravity history into compact unified diffs.
func upgradeLegacySavedDiffs(messages []model.Message) {
	for i := range messages {
		p := messages[i].Presentation
		if p == nil || len(p.Changes) == 0 {
			continue
		}
		var copied bool
		for j, ch := range p.Changes {
			upgraded, ok := upgradeLegacyDiff(ch.Diff)
			if !ok {
				continue
			}
			if !copied {
				view := *p
				view.Changes = append([]model.PresentedFileChange(nil), p.Changes...)
				p = &view
				messages[i].Presentation = p
				copied = true
			}
			p.Changes[j].Diff = upgraded
		}
	}
}

func upgradeLegacyDiff(diff string) (string, bool) {
	if diff == "" || strings.HasPrefix(diff, "@@ -") || strings.HasPrefix(diff, "diff ") {
		return "", false
	}
	raw := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	var before, after []string
	inPlus := false
	for _, line := range raw {
		if line == "" {
			return "", false
		}
		switch line[0] {
		case '-':
			if inPlus {
				return "", false
			}
			before = append(before, line[1:])
		case '+':
			inPlus = true
			after = append(after, line[1:])
		default:
			return "", false
		}
	}
	if len(before) == 0 && len(after) == 0 {
		return "", false
	}
	return unifiedDiffLines(before, after), true
}
