package presentation

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
	"miya/internal/textutil"
)

// IsClaudeTaskPlanTool reports whether name is a Claude Code 2.1+ incremental
// task-list mutation tool that maps onto TurnPlan.
func IsClaudeTaskPlanTool(name string) bool {
	return name == "TaskCreate" || name == "TaskUpdate"
}

// IsClaudeTaskPlanMessage reports whether m is a Claude Code TaskCreate or
// TaskUpdate tool activity message.
func IsClaudeTaskPlanMessage(m model.Message) bool {
	return strings.EqualFold(m.Kind, "claudeTool") && hasClaudeTaskToolPrefix(m.Content)
}

func hasClaudeTaskToolPrefix(content string) bool {
	return strings.HasPrefix(content, "TaskCreate\n") || strings.HasPrefix(content, "TaskUpdate\n")
}

// SyncClaudeTaskPlans replays Claude Code TaskCreate/TaskUpdate tool calls
// across a conversation's message history and attaches the cumulative task
// checklist snapshot at each task tool message onto m.Plan. Existing message
// Plan slices that already match are left untouched to preserve delta hints.
func SyncClaudeTaskPlans(messages []model.Message) {
	var acc claudeTaskAccumulator
	for i := range messages {
		if !strings.EqualFold(messages[i].Kind, "claudeTool") || !hasClaudeTaskToolPrefix(messages[i].Content) {
			continue
		}
		steps, ok, _ := acc.apply(messages[i])
		var want []model.PlanStep
		if ok && len(steps) > 0 {
			want = steps
		}
		if !slices.Equal(messages[i].Plan, want) {
			messages[i].Plan = want
		}
	}
}

type claudeTaskEntry struct {
	id      string
	subject string
	status  string
}

type claudeTaskAccumulator struct {
	tasks              []claudeTaskEntry
	highestExplicitNum int
	nextAutoNum        int
}

func (acc *claudeTaskAccumulator) apply(m model.Message) (steps []model.PlanStep, handled bool, clearedAll bool) {
	if !strings.EqualFold(m.Kind, "claudeTool") || m.Status == "failed" {
		return nil, false, false
	}
	name, input := chattext.ToolCall(m)
	if !IsClaudeTaskPlanTool(name) {
		return nil, false, false
	}
	if acc.nextAutoNum <= 0 {
		acc.nextAutoNum = 1
	}

	switch name {
	case "TaskCreate":
		subject := textutil.FirstNonEmpty(
			chattext.InputString(input, "subject", "title", "content"),
			chattext.InputString(input, "activeForm"),
		)
		if subject == "" {
			return acc.planSteps(), false, false
		}
		id := parseCreatedTaskID(m.Content)
		if id != "" {
			if n, err := strconv.Atoi(id); err == nil && n > 0 {
				if n <= acc.highestExplicitNum {
					// Claude Code restarted its task ID counter (e.g. post-compaction).
					acc.tasks = nil
					acc.highestExplicitNum = 0
					acc.nextAutoNum = 1
				}
				if n > acc.highestExplicitNum {
					acc.highestExplicitNum = n
				}
				if n >= acc.nextAutoNum {
					acc.nextAutoNum = n + 1
				}
			}
			if idx := acc.indexOf(id); idx >= 0 {
				acc.tasks[idx].subject = subject
				acc.tasks[idx].status = "pending"
				out := acc.planSteps()
				return out, len(out) > 0, false
			}
		} else {
			id = strconv.Itoa(acc.nextAutoNum)
			acc.nextAutoNum++
		}
		acc.tasks = append(acc.tasks, claudeTaskEntry{id: id, subject: subject, status: "pending"})
		out := acc.planSteps()
		return out, len(out) > 0, false

	case "TaskUpdate":
		id := claudeTaskID(input)
		if id == "" {
			return acc.planSteps(), false, false
		}
		rawStatus := strings.ToLower(strings.TrimSpace(chattext.InputString(input, "status")))
		newSubject := chattext.InputString(input, "subject", "title")
		idx := acc.indexOf(id)
		if rawStatus == "deleted" {
			hadTasks := len(acc.tasks) > 0
			if idx >= 0 {
				acc.tasks = append(acc.tasks[:idx], acc.tasks[idx+1:]...)
			}
			out := acc.planSteps()
			return out, len(out) > 0, hadTasks && len(out) == 0
		}
		if idx >= 0 {
			if newSubject != "" {
				acc.tasks[idx].subject = newSubject
			}
			if rawStatus != "" {
				acc.tasks[idx].status = normalizePlanStepStatus(rawStatus)
			}
			out := acc.planSteps()
			return out, len(out) > 0, false
		}
		if newSubject != "" {
			status := "pending"
			if rawStatus != "" {
				status = normalizePlanStepStatus(rawStatus)
			}
			acc.tasks = append(acc.tasks, claudeTaskEntry{id: id, subject: newSubject, status: status})
			if n, err := strconv.Atoi(id); err == nil && n >= acc.nextAutoNum {
				acc.nextAutoNum = n + 1
			}
			out := acc.planSteps()
			return out, len(out) > 0, false
		}
		return nil, false, false
	}
	return nil, false, false
}

func (acc *claudeTaskAccumulator) indexOf(id string) int {
	for i := range acc.tasks {
		if acc.tasks[i].id == id {
			return i
		}
	}
	return -1
}

func (acc *claudeTaskAccumulator) planSteps() []model.PlanStep {
	if len(acc.tasks) == 0 {
		return nil
	}
	out := make([]model.PlanStep, len(acc.tasks))
	for i, t := range acc.tasks {
		out[i] = model.PlanStep{Step: t.subject, Status: t.status}
	}
	return out
}

func planStepsToPresented(steps []model.PlanStep) []model.PresentedPlanStep {
	if len(steps) == 0 {
		return nil
	}
	out := make([]model.PresentedPlanStep, len(steps))
	for i, s := range steps {
		out[i] = model.PresentedPlanStep{Step: s.Step, Status: normalizePlanStepStatus(s.Status)}
	}
	return out
}

func parseCreatedTaskID(content string) string {
	_, rest, ok := strings.Cut(content, "\n")
	if !ok {
		return ""
	}
	for _, line := range strings.Split(rest, "\n") {
		line = strings.TrimSpace(line)
		after, hasPrefix := strings.CutPrefix(line, "Task #")
		if !hasPrefix {
			continue
		}
		id, _, found := strings.Cut(after, " created successfully")
		if !found {
			continue
		}
		id = strings.TrimSpace(id)
		if id != "" && !strings.ContainsAny(id, " \t") {
			return id
		}
	}
	return ""
}

func claudeTaskID(input map[string]any) string {
	for _, key := range []string{"taskId", "task_id", "id"} {
		switch v := input[key].(type) {
		case string:
			if s := strings.TrimPrefix(strings.TrimSpace(v), "#"); s != "" {
				return s
			}
		case float64:
			if v > 0 && v == float64(int64(v)) {
				return strconv.FormatInt(int64(v), 10)
			}
		}
	}
	return ""
}

func normalizePlanStepStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "in_progress", "inprogress":
		return "inProgress"
	case "completed", "done":
		return "completed"
	case "failed":
		return "failed"
	case "skipped", "cancelled", "canceled":
		return "skipped"
	default:
		return "pending"
	}
}

func isLegacyUpdateStepsTitle(title string) bool {
	s := strings.TrimSpace(title)
	if rest, ok := strings.CutPrefix(s, "Run "); ok {
		s = strings.TrimSpace(rest)
	}
	s = strings.TrimPrefix(s, "default_api:")
	return s == "update_steps"
}

func updateStepsPlan(raw string) []model.PresentedPlanStep {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return nil
	}
	var payload struct {
		Steps []struct {
			Title   string `json:"title"`
			Step    string `json:"step"`
			Content string `json:"content"`
			Status  string `json:"status"`
		} `json:"steps"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil || len(payload.Steps) == 0 {
		return nil
	}
	steps := make([]model.PresentedPlanStep, 0, len(payload.Steps))
	for _, item := range payload.Steps {
		step := textutil.FirstNonEmpty(strings.TrimSpace(item.Title), strings.TrimSpace(item.Step), strings.TrimSpace(item.Content))
		if step == "" {
			continue
		}
		steps = append(steps, model.PresentedPlanStep{
			Step:   step,
			Status: normalizePlanStepStatus(item.Status),
		})
	}
	return steps
}
