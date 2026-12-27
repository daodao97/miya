package claude

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"miya/internal/agent/claude/generation"
	"miya/internal/agent/claude/native/transcript"
	"miya/internal/agent/cli"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/uiruntime"
)

// titled are the sessions this process named or found named: each is
// asked about once, whatever came of it.
var titled sync.Map

// TitleGenerator names a conversation from the person's request and the
// answer to it.
type TitleGenerator func(ctx context.Context, cfg cli.Config, request, reply string) (string, error)

// generateTitle names conversations: none under tests, which would
// otherwise ask a real Claude Code, unless one sets its own.
var generateTitle = func() TitleGenerator {
	if testing.Testing() {
		return nil
	}
	return generation.Title
}()

// UseTitleGenerator names conversations with f until the returned function
// restores the one before: for tests.
func UseTitleGenerator(f TitleGenerator) (restore func()) {
	before := generateTitle
	generateTitle = f
	return func() { generateTitle = before }
}

// nameAfterTurn gives a conversation Claude Code left without a name one,
// after its first turn that ended well, as Claude Code does for its own
// interactive sessions and not for those Miya runs. The name is written to
// the session, so it outlasts the service and shows in Claude Code too.
func (b Adapter) nameAfterTurn(id int) {
	c := b.host
	generate := generateTitle
	if generate == nil {
		return
	}
	t := c.ThreadWithID(id)
	// An automation names its runs; a read-only conversation is not ours.
	if t.ServerID == "" || t.Automation != "" || t.ReadOnly {
		return
	}
	request, reply := titleSources(t)
	if request == "" {
		return
	}
	snap := c.Snapshot()
	profileID := t.ProfileID
	if profileID == "" {
		profileID = snap.ProfileID
	}
	if _, seen := titled.LoadOrStore(profileID+"\x00"+t.ServerID, true); seen {
		return
	}
	cfg := cli.Config{Binary: snap.Binary, Args: append([]string(nil), snap.Args...), Env: append([]string(nil), snap.Env...)}
	cwd, sid, configDir, parent := c.ThreadWorkspace(id), t.ServerID, snap.ConfigDir, c.Context()
	if parent == nil {
		parent = context.Background()
	}
	uiruntime.GoAsync(func() {
		path := transcript.FindIn(configDir, cwd, sid)
		if path == "" {
			return
		}
		if session, ok := transcript.Summarize(path); !ok || session.Named {
			return
		}
		ctx, cancel := context.WithTimeout(parent, time.Minute)
		defer cancel()
		title, err := generate(ctx, cfg, request, reply)
		if err != nil || transcript.AppendAITitle(path, sid, title) != nil {
			return
		}
		c.Dispatch(func() {
			c.Update(id, func(t *model.Thread) {
				if t.ServerID == sid {
					t.Title = title
				}
			})
		})
	})
}

// titleSources are what a conversation is named by: the person's first
// request and the latest answer to it.
func titleSources(t model.Thread) (request, reply string) {
	for _, m := range t.Messages {
		if m.Role == "user" && !m.MemoryControl && strings.TrimSpace(m.Content) != "" {
			request = model.ImagePlaceholder.ReplaceAllString(msgfmt.WithoutBotIntro(m.Content), "")
			break
		}
	}
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if m := t.Messages[i]; m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
			reply = m.Content
			break
		}
	}
	return strings.TrimSpace(request), strings.TrimSpace(reply)
}
