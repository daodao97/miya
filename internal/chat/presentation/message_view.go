package presentation

import (
	"fmt"
	"strings"

	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
	"miya/internal/memory"
	"miya/internal/textutil"
	"miya/locales"
)

// Message is the adapter projection for stored and live messages. New
// integrations supply Presentation directly; legacy native shapes are handled
// here so neither desktop nor phone imports a provider implementation.
func Message(m model.Message) model.MessagePresentation {
	if m.Presentation != nil {
		out := *m.Presentation
		if m.Role == "user" {
			out.Content = memory.StripContext(out.Content)
		}
		// Older Antigravity history and cached messages can carry these names.
		switch out.Icon {
		case "terminal":
			out.Icon = "terminal-2"
		case "lightbulb":
			out.Icon = "bulb"
		case "":
			out.Icon = ActivityIcon(m)
		}
		if strings.EqualFold(m.Kind, "reasoning") {
			out.Content = ReasoningContent(out.Content)
			if isDefaultReasoningTitle(out.Title) {
				out.Title = reasoningTitle(m)
			}
		}
		if len(out.Plan) == 0 && isLegacyUpdateStepsTitle(out.Title) {
			if steps := updateStepsPlan(textutil.FirstNonEmpty(out.Content, m.Content)); len(steps) > 0 {
				out.Plan = steps
				out.Title = PlanSummaryLabel(steps)
				out.Icon = "stack-2"
				out.Action = ""
				out.Content = ""
			}
		}
		if len(out.Plan) > 0 && isDefaultPlanTitle(out.Title) {
			out.Title = PlanSummaryLabel(out.Plan)
		}
		return out
	}
	out := model.MessagePresentation{Content: m.Content, Title: legacyActivityTitle(m), Icon: ActivityIcon(m), Format: "text"}
	if m.Role == "user" {
		out.Content = chattext.CommandText(memory.StripContext(m.Content))
	}
	var claudeToolName string
	switch strings.ToLower(m.Kind) {
	case "reasoning":
		out.Content = ReasoningContent(out.Content)
		out.Format = "markdown"
	case "plan":
		out.Format = "markdown"
	case "diff":
		out.Format = "diff"
	case "filechange":
		if m.Item != nil {
			out.Format = "files"
			for _, change := range m.Item.Changes {
				out.Changes = append(out.Changes, model.PresentedFileChange{Path: change.Path, Diff: change.Diff})
			}
		}
	case "claudetool":
		name, input := chattext.ToolCall(m)
		claudeToolName = name
		if name == "TodoWrite" {
			if steps := claudeTodoPlan(input); len(steps) > 0 {
				out.Plan = steps
				out.Title = PlanSummaryLabel(steps)
			}
		}
	}
	for _, step := range m.Plan {
		out.Plan = append(out.Plan, model.PresentedPlanStep{Step: step.Step, Status: normalizePlanStepStatus(step.Status)})
	}
	if IsClaudeTaskPlanTool(claudeToolName) && len(out.Plan) > 0 {
		out.Title = PlanSummaryLabel(out.Plan)
	}
	return out
}

func isDefaultReasoningTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case "", "Thought", "Thinking…", tr("Thought"), tr("Thinking…"),
		locales.TextIn("zh-Hans", "Thought"), locales.TextIn("zh-Hans", "Thinking…"):
		return true
	}
	return false
}

func isDefaultPlanTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case "", "Plan", tr("Plan"), locales.TextIn("zh-Hans", "Plan"):
		return true
	}
	return false
}

func reasoningTitle(m model.Message) string {
	if m.Status == "inProgress" || m.Status == "in_progress" {
		return tr("Thinking…")
	}
	if m.StartedAtMs > 0 && m.CompletedAtMs >= m.StartedAtMs+1000 {
		return tr("Thought for ") + FormatElapsed(m.CompletedAtMs-m.StartedAtMs)
	}
	return tr("Thought")
}

// PlanSummaryLabel summarizes a plan's progress (completed/total plus failed/skipped counts).
func PlanSummaryLabel(steps []model.PresentedPlanStep) string {
	if len(steps) == 0 {
		return tr("Proposed plan")
	}
	done, failed, skipped := 0, 0, 0
	for _, p := range steps {
		switch strings.ToLower(p.Status) {
		case "completed", "done":
			done++
		case "failed":
			failed++
		case "skipped":
			skipped++
		}
	}
	label := fmt.Sprintf(tr("Plan · %d / %d completed"), done, len(steps))
	if failed == 1 {
		label += " · " + tr("1 failed")
	} else if failed > 1 {
		label += " · " + fmt.Sprintf(tr("%d failed"), failed)
	}
	if skipped == 1 {
		label += " · " + tr("1 skipped")
	} else if skipped > 1 {
		label += " · " + fmt.Sprintf(tr("%d skipped"), skipped)
	}
	return label
}

// ReasoningPreview returns the latest meaningful plain line of a reasoning body
// for compact single-line live previews while thinking.
func ReasoningPreview(content string) string {
	content = ReasoningContent(content)
	if strings.TrimSpace(content) == "" {
		return ""
	}
	lines := strings.Split(content, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		line = strings.TrimLeft(line, "#>*•- ")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "__", "")
		line = strings.ReplaceAll(line, "`", "")
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			return textutil.ClipRunes(line, 120)
		}
	}
	return ""
}

func claudeTodoPlan(input map[string]any) []model.PresentedPlanStep {
	raw, _ := input["todos"].([]any)
	if len(raw) == 0 {
		return nil
	}
	steps := make([]model.PresentedPlanStep, 0, len(raw))
	for _, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		step := textutil.FirstNonEmpty(stringField(entry, "content"), stringField(entry, "step"), stringField(entry, "activeForm"))
		if step == "" {
			continue
		}
		steps = append(steps, model.PresentedPlanStep{Step: step, Status: normalizePlanStepStatus(stringField(entry, "status"))})
	}
	return steps
}

func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

// ReasoningContent removes old status placeholders from summary bodies,
// including messages retained by older services and phone caches.
func ReasoningContent(content string) string {
	switch strings.TrimSpace(strings.ReplaceAll(content, "...", "…")) {
	case "", "Thinking…", locales.TextIn("zh-Hans", "Thinking…"):
		return ""
	default:
		return content
	}
}

func legacyActivityTitle(m model.Message) string {
	active := m.Status == "inProgress" || m.Status == "in_progress"
	switch strings.ToLower(m.Kind) {
	case "claudetool":
		return chattext.ToolTitle(m)
	case "handoff":
		if m.HandoffTitle != "" {
			return tr("Handed off to conversation \"") + m.HandoffTitle + "\""
		}
		return tr("Handed off to another conversation")
	case "reasoning":
		return reasoningTitle(m)
	case "commandexecution":
		if m.Item != nil && len(m.Item.CommandActions) > 0 {
			a := m.Item.CommandActions[0]
			switch a.Type {
			case "read":
				return tr("Read ") + textutil.FirstNonEmpty(a.Name, a.Path, tr("Files"))
			case "search":
				return tr("Searched ") + textutil.FirstNonEmpty(a.Query, a.Path, tr("Files"))
			case "listFiles":
				return tr("Listed ") + textutil.FirstNonEmpty(a.Path, tr("Files"))
			}
		}
		verb := tr("Ran ")
		if active {
			verb = tr("Running ")
		} else if m.Status == "failed" {
			verb = tr("Failed · ")
		} else if m.Status == "interrupted" {
			verb = tr("Stopped · ")
		}
		if m.Item != nil && m.Item.Command != "" {
			return verb + strings.SplitN(m.Item.Command, "\n", 2)[0]
		}
		return verb + "command"
	case "filechange":
		verb := tr("Edited")
		if active {
			verb = tr("Editing")
		} else if m.Status == "failed" {
			verb = tr("Failed to edit")
		}
		if m.Item != nil {
			return fmt.Sprintf("%s %d files", verb, len(m.Item.Changes))
		}
		return verb + " files"
	case "plan":
		if len(m.Plan) > 0 {
			steps := make([]model.PresentedPlanStep, len(m.Plan))
			for i, p := range m.Plan {
				steps[i] = model.PresentedPlanStep{Step: p.Step, Status: p.Status}
			}
			return PlanSummaryLabel(steps)
		}
		return tr("Proposed plan")
	case "mcptoolcall", "dynamictoolcall":
		if m.Item != nil {
			name := strings.Trim(m.Item.Server+" · "+m.Item.Tool, " ·")
			if name != "" {
				if active {
					return tr("Calling ") + name
				}
				return tr("Called ") + name
			}
		}
	case "websearch":
		if m.Item != nil {
			if active {
				return tr("Searching · ") + m.Item.Query
			}
			return tr("Searched · ") + m.Item.Query
		}
	case "diff":
		return tr("Changes in this turn")
	}
	return chattext.MessageLabel(m.Kind)
}
