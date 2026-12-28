package widgets

import (
	"strings"
	"time"
)

func MemoryKindLabel(kind string) string {
	switch kind {
	case "preference":
		return tr("Preference")
	case "fact":
		return tr("Fact")
	case "progress":
		return tr("Progress")
	}
	return kind
}

func MemoryStateLabel(state string) string {
	switch state {
	case "active":
		return tr("Active")
	case "expired":
		return tr("Expired")
	case "forgotten":
		return tr("Forgotten")
	case "promoted":
		return tr("Promoted")
	case "superseded":
		return tr("Updated")
	case "conflicted":
		return tr("Conflict · Needs verification")
	case "merged":
		return tr("Merged into another memory")
	}
	return state
}

func MemoryTime(t time.Time) string {
	if t.IsZero() {
		return tr("Not set")
	}
	return t.Local().Format("2006-01-02 15:04")
}

// MemoryPeriod omits dates the record doesn't provide. The desktop list
// has room for both dates inline, the phone shows each on its own line.
func MemoryPeriod(observed, until time.Time, multiline bool) string {
	var text string
	if !observed.IsZero() {
		text = tr("As of ") + MemoryTime(observed)
	}
	if until.IsZero() {
		return text
	}
	if text == "" || multiline {
		return strings.TrimPrefix(text+tr("\nExpires ")+MemoryTime(until), "\n")
	}
	return text + tr(" · Expires ") + MemoryTime(until)
}
