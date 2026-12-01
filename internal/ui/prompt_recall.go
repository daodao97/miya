package desktopui

import (
	"strings"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
)

// promptRecall brings back what the person sent in the conversation: ↑ in
// an empty composer shows the newest, again the one before; ↓ comes
// forward, and past the newest the composer is empty again. Once edited,
// a recalled prompt is a draft like any other and the arrows move the
// caret.
type promptRecall struct {
	// thread is the conversation recalled in; index the prompt shown, 0
	// the newest; text what was put in the composer, to tell it from a
	// draft.
	thread, index int
	text          string
	active        bool
}

// showing reports whether the composer of thread holds the recalled prompt
// as it was put there.
func (r promptRecall) showing(thread int, draft string) bool {
	return r.active && r.thread == thread && r.text == draft
}

// step moves the recall by delta, +1 to an older prompt, -1 to a newer one,
// among prompts, the newest first, and returns the text for the composer
// and whether the key recalls at all.
func (r *promptRecall) step(thread int, draft string, prompts []string, delta int) (string, bool) {
	showing := r.showing(thread, draft)
	if !showing && draft != "" {
		return "", false
	}
	index := -1
	if showing {
		index = r.index
	}
	next := index + delta
	switch {
	case next >= len(prompts):
		// Past the oldest: stay on it.
		return draft, len(prompts) > 0
	case next < 0:
		// Past the newest: the composer is empty again.
		*r = promptRecall{}
		return "", showing
	}
	*r = promptRecall{thread: thread, index: next, text: prompts[next], active: true}
	return prompts[next], true
}

// sentPrompts are the messages the person sent in t, the newest first,
// without repeats of the one after: those of delegations, handoffs and
// automations are not theirs to recall.
func sentPrompts(t model.Thread, draftOf func(model.Message) string) []string {
	var out []string
	for i := len(t.Messages) - 1; i >= 0; i-- {
		m := t.Messages[i]
		if m.Role != "user" || m.MemoryControl || m.HandoffTitle != "" || len(m.Delegations) > 0 || msgfmt.MessageSourceOf(m) != nil {
			continue
		}
		text := draftOf(m)
		if strings.TrimSpace(text) == "" || len(out) > 0 && out[len(out)-1] == text {
			continue
		}
		out = append(out, text)
	}
	return out
}
