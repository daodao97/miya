package presentation

import (
	"strings"

	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
)

// TurnPlan holds the latest structured step checklist reported during a turn.
type TurnPlan struct {
	MessageID int
	Steps     []model.PresentedPlanStep
}

// ExtractTurnPlan hoists the latest non-empty plan from messages and removes
// pure plan activity rows from the inline stream so they are not buried inside
// collapsed tool runs.
func ExtractTurnPlan(messages []model.Message) (TurnPlan, []model.Message) {
	var plan TurnPlan
	var acc claudeTaskAccumulator
	var hoisted []bool
	markHoisted := func(idx int) {
		if hoisted == nil {
			hoisted = make([]bool, len(messages))
		}
		hoisted[idx] = true
	}
	hasHoisted := false
	for i, m := range messages {
		if strings.EqualFold(m.Kind, "claudeTool") && m.Status != "failed" && hasClaudeTaskToolPrefix(m.Content) {
			name, input := chattext.ToolCall(m)
			if IsClaudeTaskPlanTool(name) {
				accSteps, accOK, clearedAll := acc.apply(m)
				if len(m.Plan) > 0 {
					plan = TurnPlan{MessageID: m.ID, Steps: planStepsToPresented(m.Plan)}
					markHoisted(i)
					hasHoisted = true
					continue
				}
				if name == "TaskUpdate" && strings.EqualFold(strings.TrimSpace(stringField(input, "status")), "deleted") && (clearedAll || hasHoisted) {
					markHoisted(i)
					plan = TurnPlan{}
					hasHoisted = false
					continue
				}
				if accOK && len(accSteps) > 0 {
					plan = TurnPlan{MessageID: m.ID, Steps: planStepsToPresented(accSteps)}
					markHoisted(i)
					hasHoisted = true
				}
				continue
			}
		}
		if !isHoistablePlan(m) {
			continue
		}
		if steps := Message(m).Plan; len(steps) > 0 {
			plan = TurnPlan{MessageID: m.ID, Steps: steps}
			markHoisted(i)
			hasHoisted = true
		}
	}
	if !hasHoisted || len(plan.Steps) == 0 {
		return TurnPlan{}, messages
	}
	filtered := make([]model.Message, 0, len(messages))
	for i, m := range messages {
		if hoisted[i] {
			continue
		}
		filtered = append(filtered, m)
	}
	return plan, filtered
}

func isHoistablePlan(m model.Message) bool {
	if strings.EqualFold(m.Kind, "plan") {
		return true
	}
	if m.Presentation != nil && isLegacyUpdateStepsTitle(m.Presentation.Title) {
		return true
	}
	if strings.EqualFold(m.Kind, "claudeTool") {
		name, _ := chattext.ToolCall(m)
		return name == "TodoWrite"
	}
	return false
}

// WindowPlanSteps keeps a long live plan compact by showing up to maxVisible
// steps centered around the active step, reporting how many earlier and later
// steps were omitted.
func WindowPlanSteps(steps []model.PresentedPlanStep, maxVisible int) (visible []model.PresentedPlanStep, hiddenBefore, hiddenAfter int) {
	if maxVisible <= 0 || len(steps) <= maxVisible {
		return steps, 0, 0
	}
	focus := -1
	for i, s := range steps {
		if s.Status == "inProgress" || s.Status == "in_progress" {
			focus = i
			break
		}
	}
	if focus < 0 {
		for i, s := range steps {
			if s.Status == "pending" || s.Status == "" {
				focus = i
				break
			}
		}
	}
	if focus < 0 {
		focus = len(steps) - 1
	}
	start := max(0, focus-2)
	if start+maxVisible > len(steps) {
		start = len(steps) - maxVisible
	}
	end := start + maxVisible
	return steps[start:end], start, len(steps) - end
}

// FailedActivities returns all failed messages in an ActivityRun.
func FailedActivities(messages []model.Message) []model.Message {
	var failed []model.Message
	for _, m := range messages {
		if m.Status == "failed" {
			failed = append(failed, m)
		}
	}
	return failed
}

// ActivityBlock is one entry inside an expanded ActivityRun: either a single
// high-signal activity or a secondary collapsible group of consecutive
// completed read-only exploration steps.
type ActivityBlock struct {
	ID       int
	Grouped  bool
	Messages []model.Message
}

const (
	secondaryGroupMinRunLen = 6
	secondaryGroupMinBatch  = 3
)

// IsReadOnlyExploration reports whether m is a completed low-signal exploration
// activity (file read, search, listing, or completed reasoning) suitable for
// secondary folding inside a large expanded run.
func IsReadOnlyExploration(m model.Message) bool {
	if m.Status != "completed" || len(m.Agents) > 0 {
		return false
	}
	switch strings.ToLower(m.Kind) {
	case "reasoning", "websearch":
		return true
	case "claudetool":
		name, _ := chattext.ToolCall(m)
		switch name {
		case "Read", "NotebookRead", "Grep", "Glob", "LS", "WebSearch", "WebFetch", "TaskList", "TaskGet":
			return true
		}
		return false
	case "commandexecution":
		if m.Item == nil || len(m.Item.CommandActions) == 0 {
			return false
		}
		for _, a := range m.Item.CommandActions {
			switch a.Type {
			case "read", "search", "listFiles":
			default:
				return false
			}
		}
		return true
	default:
		if m.Presentation == nil || len(m.Presentation.Changes) > 0 {
			return false
		}
		switch m.Presentation.Action {
		case "read", "search", "list":
			return true
		}
		return false
	}
}

// ExpandedActivityBlocks groups contiguous completed read-only exploration
// steps (len >= 3) when an expanded run has at least 6 items, keeping edits,
// shell commands, failures, active items, and subagents directly visible.
func ExpandedActivityBlocks(messages []model.Message) []ActivityBlock {
	if len(messages) < secondaryGroupMinRunLen {
		blocks := make([]ActivityBlock, len(messages))
		for i, m := range messages {
			blocks[i] = ActivityBlock{ID: m.ID, Messages: []model.Message{m}}
		}
		return blocks
	}
	var blocks []ActivityBlock
	for i := 0; i < len(messages); {
		if !IsReadOnlyExploration(messages[i]) {
			blocks = append(blocks, ActivityBlock{ID: messages[i].ID, Messages: []model.Message{messages[i]}})
			i++
			continue
		}
		j := i + 1
		for j < len(messages) && IsReadOnlyExploration(messages[j]) {
			j++
		}
		if j-i >= secondaryGroupMinBatch {
			blocks = append(blocks, ActivityBlock{ID: messages[i].ID, Grouped: true, Messages: messages[i:j]})
		} else {
			for k := i; k < j; k++ {
				blocks = append(blocks, ActivityBlock{ID: messages[k].ID, Messages: []model.Message{messages[k]}})
			}
		}
		i = j
	}
	return blocks
}
