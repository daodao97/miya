package presentation

import (
	"regexp"
	"strings"

	"miya/internal/chat/model"
)

// automationRun finds the name in what an automation's run is sent
// (automation.RunMessage).
var automationRun = regexp.MustCompile(`\n---\n(?s:.*?)This is Miya automation "(.*?)"\. Before finishing`)

// IsUserPrompt distinguishes a person's input from internal messages that
// also use the user role, including retries and handoffs.
func IsUserPrompt(m model.Message) bool {
	return m.Role == "user" && !m.MemoryControl && m.HandoffTitle == "" &&
		len(m.Delegations) == 0 && MessageSourceOf(m) == nil
}

// MessageSourceOf is who sent a user message the person did not write, or
// nil when they wrote it. The sender Miya noted as it sent the message
// comes first; one an agent's own history gave back has none, and the
// messages of automations and of continuing after an error are told by
// their text.
func MessageSourceOf(m model.Message) *model.MessageSource {
	if m.Role != "user" {
		return nil
	}
	if m.From != nil {
		return m.From
	}
	text := strings.TrimSpace(m.Content)
	switch {
	case text == RetryContinuePrompt:
		return &model.MessageSource{Kind: model.SourceRetry}
	case strings.HasPrefix(text, "Check failed (round "):
		return &model.MessageSource{Kind: model.SourceAutomation}
	}
	if match := automationRun.FindStringSubmatch(text); match != nil {
		return &model.MessageSource{Kind: model.SourceAutomation, Title: match[1]}
	}
	return nil
}
