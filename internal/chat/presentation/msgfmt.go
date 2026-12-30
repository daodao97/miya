// Package msgfmt turns conversation messages into what the desktop and the
// phone show: grouped activity, labels, attachments, timings and token rates.
package presentation

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"miya/internal/chat/model"
	chattext "miya/internal/chat/text"
	"miya/internal/memory"
	"miya/internal/textutil"
	"miya/locales"
)

var attachmentImagePath = regexp.MustCompile(`(?i)<image\b[^>]*\bpath=["']([^"']+)["']`)

// History reads and live events may assign different runtime IDs to the same
// item. Keep its view (and parsed Markdown) across that transition.
func MessageViewKey(m model.Message) any {
	if m.ItemID != "" && m.ItemID != "pending-user" {
		return struct{ Turn, Item string }{m.TurnID, m.ItemID}
	}
	return m.ID
}

func AttachmentImages(text string) []string {
	var images []string
	for _, match := range attachmentImagePath.FindAllStringSubmatch(text, -1) {
		if len(match) > 1 {
			if uri := chattext.LocalImageURI(match[1]); uri != "" {
				images = append(images, uri)
			}
		}
	}
	return images
}

// attachmentDisplay renders sent attachments consistently across agents and
// submission modes: images as previews, other files as a line each.
func AttachmentDisplay(text string, paths []string) (string, []string) {
	var images []string
	for _, path := range paths {
		if strings.HasPrefix(mime.TypeByExtension(filepath.Ext(path)), "image/") {
			if uri := chattext.LocalImageURI(path); uri != "" {
				images = append(images, uri)
				continue
			}
		}
		text += "\n📎 " + filepath.Base(path)
	}
	return text, images
}

// Keep the actual attachment paths for a resend; older transcripts may only
// retain image URLs, which need to become local paths again.
func MessageAttachments(m model.Message) []string {
	paths := append([]string(nil), m.Attachments...)
	for _, src := range m.Images {
		if strings.HasPrefix(src, "data:") {
			src = ImageSource(src)
		}
		if strings.HasPrefix(src, "file://") {
			u, err := url.Parse(src)
			if err != nil {
				continue
			}
			src = u.Path
		}
		if !filepath.IsAbs(src) {
			continue
		}
		found := false
		for _, path := range paths {
			found = found || path == src
		}
		if !found {
			paths = append(paths, src)
		}
	}
	return paths
}

// MessageDraft is a user message's text as the person wrote it in the composer.
func MessageDraft(m model.Message) string {
	content := WithoutBotIntro(Message(m).Content)
	body, _ := model.SplitReferenceContext(content)
	return withoutAttachmentLabels(body, m.Attachments)
}

// Remove only attachment display suffixes we can resend as real attachments.
// Keep the original reference tokens and their send-time context snapshots.
func MessagePrompt(m model.Message) string {
	if m.Presentation != nil {
		m.Content = m.Presentation.Content
	}
	return withoutAttachmentLabels(chattext.CommandText(m.Content), MessageAttachments(m))
}

func withoutAttachmentLabels(text string, paths []string) string {
	text = strings.TrimSpace(model.ImagePlaceholder.ReplaceAllString(text, ""))
	for i := len(paths) - 1; i >= 0; i-- {
		label := "📎 " + filepath.Base(paths[i])
		if text == label {
			return ""
		}
		text = strings.TrimSuffix(text, "\n"+label)
	}
	return strings.TrimSpace(text)
}

func ImageSource(src string) string {
	if !strings.HasPrefix(src, "data:image/") {
		return NativeText(src)
	}
	header, payload, ok := strings.Cut(src, ",")
	if !ok {
		return ""
	}
	var data []byte
	var err error
	if strings.HasSuffix(header, ";base64") {
		data, err = base64.StdEncoding.DecodeString(payload)
	} else {
		var decoded string
		decoded, err = url.PathUnescape(payload)
		data = []byte(decoded)
	}
	if err != nil {
		return ""
	}
	dir := filepath.Join(os.TempDir(), "quickgui-image-cache")
	if os.MkdirAll(dir, 0700) != nil {
		return ""
	}
	mimeType := strings.Split(strings.TrimPrefix(header, "data:"), ";")[0]
	ext := ".img"
	if extensions, _ := mime.ExtensionsByType(mimeType); len(extensions) > 0 {
		ext = extensions[0]
	}
	path := filepath.Join(dir, fmt.Sprintf("%x%s", sha256.Sum256(data), ext))
	if _, err := os.Stat(path); err != nil {
		if os.WriteFile(path, data, 0600) != nil {
			return ""
		}
	}
	return chattext.LocalImageURI(path)
}

// Leave headroom below the native protocol's 1 MiB string limit.
func NativeText(value string) string {
	const limit = 512 * 1024
	if len(value) <= limit {
		return value
	}
	end := limit
	for end > 0 && value[end]&0xc0 == 0x80 {
		end--
	}
	return value[:end] + tr("\n[Content truncated for display]")
}

func JsonText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return textutil.Bounded(text)
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	return textutil.Bounded(string(b))
}

func MessageIcon(kind string) string {
	switch strings.ToLower(kind) {
	case "commandexecution", "functioncalloutput":
		return "terminal-2"
	case "mcptoolcall", "dynamictoolcall":
		return "plug"
	case "filechange":
		return "edit"
	case "diff":
		return "file-diff"
	case "imageview", "imagegeneration":
		return "photo"
	case "websearch":
		return "globe"
	case "reasoning":
		return "bulb"
	case "sleep":
		return "clock"
	case "plan":
		return "list-check"
	case "collabagenttoolcall", "subagentactivity", "handoff":
		return "stack-2"
	case "enteredreviewmode", "exitedreviewmode":
		return "eye"
	case "contextcompaction":
		return "archive"
	case "hookprompt":
		return "webhook"
	default:
		return "message-circle"
	}
}

type MessageGroup struct {
	ID            int
	User          bool
	TurnID        string
	Messages      []model.Message
	Streaming     bool
	Timestamp     int64
	ShowTimestamp bool
	DiffStats     model.DiffLineStats
	// Files are the files the reply changed (TurnFiles).
	Files []FileChange
}

const CollapsedThreadCount = 5

// displayedThreads keeps a busy project sidebar compact while preserving the
// newest conversations. The full list remains owned by the controller.
func DisplayedThreads(all []model.Thread, expanded bool) []model.Thread {
	all = append([]model.Thread(nil), all...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].LastActivityAt > all[j].LastActivityAt })
	if expanded || len(all) <= CollapsedThreadCount {
		return all
	}
	return all[:CollapsedThreadCount]
}

// A person can continue a run as a conversation. Keep its automation
// identity for the run history, but list it like other conversations.
func automationOnly(t model.Thread) bool {
	return t.Automation != "" && !t.AutomationUserReply
}

// SplitAutomationThreads folds unattended runs unless they still need
// attention (running, unread or open).
func SplitAutomationThreads(all []model.Thread, keep func(model.Thread) bool) (threads, runs []model.Thread) {
	for _, t := range all {
		if automationOnly(t) && !keep(t) {
			runs = append(runs, t)
		} else {
			threads = append(threads, t)
		}
	}
	return threads, runs
}

func ThreadMessageGroups(t model.Thread, groups []MessageGroup) []MessageGroup {
	if !t.Busy {
		// Older services recorded completion only on the thread. Recover its
		// latest response without mutating the controller's message slice.
		if len(groups) > 0 && t.StartedAtMs > 0 && t.CompletedAtMs >= t.StartedAtMs {
			g := &groups[len(groups)-1]
			if !g.User {
				g.Messages = append([]model.Message(nil), g.Messages...)
				for i := range g.Messages {
					if g.Messages[i].CompletedAtMs == 0 {
						g.Messages[i].StartedAtMs = t.StartedAtMs
						g.Messages[i].CompletedAtMs = t.CompletedAtMs
					}
				}
			}
		}
		return groups
	}
	for i := range groups {
		if groups[i].User {
			continue
		}
		if t.TurnID == "" {
			groups[i].Streaming = i == len(groups)-1
			continue
		}
		for _, m := range groups[i].Messages {
			if m.TurnID == t.TurnID {
				groups[i].Streaming = true
				break
			}
		}
	}
	return groups
}

// Group protocol items for presentation without merging or modifying their data.
// Tool activity belongs to the same response; a user message or new turn separates it.
// EmptyThought reports whether m is a completed reasoning item with no text
// to show. One in progress still shows "Thinking…", and one of no known
// state keeps its place among the activities.
func EmptyThought(m model.Message) bool {
	if !strings.EqualFold(m.Kind, "reasoning") || m.Status != "completed" {
		return false
	}
	return strings.TrimSpace(ReasoningContent(m.Content)) == ""
}

func GroupMessages(messages []model.Message) []MessageGroup {
	groups, _ := GroupMessagesWithStarts(messages)
	return groups
}

// GroupMessagesWithStarts groups messages and also returns the starting index
// in messages for each group, enabling O(1) tail-only incremental regrouping.
func GroupMessagesWithStarts(messages []model.Message) ([]MessageGroup, []int) {
	return groupMessagesWithStarts(messages, false)
}

// GroupIMMessagesWithStarts groups by speaker. A resumed turn and an
// ordinary delegation receipt both continue the same assistant's reply.
func GroupIMMessagesWithStarts(messages []model.Message) ([]MessageGroup, []int) {
	return groupMessagesWithStarts(messages, true)
}

func groupMessagesWithStarts(messages []model.Message, im bool) ([]MessageGroup, []int) {
	var groups []MessageGroup
	var starts []int
	for idx, m := range messages {
		// Old services appended automatic memory cards without an explicit flag.
		// Keep those historical records out of both desktop and phone timelines.
		if m.Role == "memory" && (m.Memory == nil || !m.Memory.Explicit) {
			continue
		}
		// A finished thought with nothing to read, as Claude Code's thinking
		// that arrives with only its signature, would show an empty "Thought".
		if EmptyThought(m) {
			continue
		}
		// The receipt before it already records that the parent read the result.
		if FoldedDelegationRead(m) {
			continue
		}
		user := m.Role == "user"
		if im && user {
			if tasks := DelegationResults(m); len(tasks) > 0 {
				// A named member speaks in their own bubble, including in a
				// mixed batch. Keep that receipt as a speaker boundary.
				m.Delegations = tasks
				user = false
				for _, task := range tasks {
					if task.RoleReply && task.Agent != "" {
						user = true
						break
					}
				}
			}
		}
		newGroup := len(groups) == 0 || user
		if !newGroup {
			last := groups[len(groups)-1]
			// The app-server may emit assistant and activity items with different
			// item/turn metadata while one response is still being assembled. Keep
			// those pieces in one response group; only two consecutive assistant
			// messages with different turns start a new response.
			lastRole := ""
			if len(last.Messages) > 0 {
				lastRole = last.Messages[len(last.Messages)-1].Role
			}
			newGroup = last.User || (!im && m.Role == "assistant" && lastRole == "assistant" && m.TurnID != "" && last.TurnID != "" && m.TurnID != last.TurnID)
		}
		if newGroup {
			groups = append(groups, MessageGroup{ID: m.ID, User: user, TurnID: m.TurnID})
			starts = append(starts, idx)
		}
		g := &groups[len(groups)-1]
		if g.TurnID == "" {
			g.TurnID = m.TurnID
		}
		g.Messages = append(g.Messages, m)
	}
	for i := range groups {
		if !groups[i].User {
			groups[i].DiffStats = model.TurnDiffStats(groups[i].Messages)
			groups[i].Files = TurnFiles(groups[i].Messages)
			if stats := groups[i].DiffStats; stats.Added == 0 && stats.Deleted == 0 {
				// Claude Code and pi report no diff: count their edits.
				groups[i].DiffStats = FilesStats(groups[i].Files)
			}
		}
		for _, m := range groups[i].Messages {
			if m.SentAtMs > 0 {
				groups[i].Timestamp = m.SentAtMs
				break
			}
		}
		if groups[i].Timestamp == 0 {
			continue
		}
		if i == 0 || groups[i-1].Timestamp == 0 || groups[i].Timestamp-groups[i-1].Timestamp >= 10*60*1000 {
			groups[i].ShowTimestamp = true
		}
	}
	return groups, starts
}

// ResponseText joins the assistant's reply between user messages. A provider
// can split one reply across several turns, each with its own footer.
func ResponseText(groups []MessageGroup, index int) string {
	if index < 0 || index >= len(groups) || groups[index].User {
		return ""
	}
	for index > 0 && !groups[index-1].User {
		index--
	}
	var parts []string
	for _, g := range groups[index:] {
		if g.User {
			break
		}
		for _, m := range g.Messages {
			if m.Role != "assistant" {
				continue
			}
			if text := FormatCitationsForCopy(Message(m).Content); strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

func MessageGroupText(g MessageGroup) string {
	var parts []string
	for _, m := range g.Messages {
		if m.Presentation != nil {
			m.Content = m.Presentation.Content
		}
		if m.Content != "" {
			parts = append(parts, m.Content)
		}
	}
	return strings.Join(parts, "\n\n")
}

func FormatMessageTimestamp(ms int64) string {
	if ms <= 0 {
		return ""
	}
	t := time.UnixMilli(ms).In(time.Local)
	now := time.Now().In(time.Local)
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("3:04 PM")
	}
	if now.After(t) && now.Sub(t) < 7*24*time.Hour {
		return t.Format("Monday 3:04 PM")
	}
	return t.Format("Jan 2, 2006 3:04 PM")
}

func TurnElapsedLabel(messages []model.Message, active bool) string {
	var start, end int64
	for _, m := range messages {
		if m.StartedAtMs > 0 && (start == 0 || m.StartedAtMs < start) {
			start = m.StartedAtMs
		}
		if m.CompletedAtMs > end {
			end = m.CompletedAtMs
		}
	}
	if start == 0 {
		return ""
	}
	if end == 0 {
		if !active {
			return ""
		}
		end = time.Now().UnixMilli()
	}
	verb := tr("Worked for ")
	if active {
		verb = tr("Working for ")
	}
	return verb + FormatElapsed(end-start)
}

func FormatElapsed(ms int64) string {
	if ms < 1000 {
		return "under 1s"
	}
	seconds := ms / 1000
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	minutes := seconds / 60
	seconds %= 60
	if minutes < 60 {
		if seconds == 0 {
			return fmt.Sprintf("%dm", minutes)
		}
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	}
	return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
}

func ThreadWorkingLabel(t model.Thread) string {
	if label := ThreadReconnectLabel(t); label != "" {
		return label
	}
	if t.StartedAtMs > 0 {
		now := time.Now().UnixMilli()
		label := tr("Working for ") + FormatElapsed(now-responseStartMs(t))
		// Output tokens restart with each segment, so the rate does too.
		if rate := ThreadTokenRateLabel(t, now-t.StartedAtMs); rate != "" {
			label += " · " + rate
		}
		return label
	}
	if t.Status != "" {
		return tr(t.Status)
	}
	return tr("Waiting for agent…")
}

// A response can run in several segments: Claude Code resumes it when
// background work reports back, without a new request. Each segment restarts
// the thread's clock, so use the earliest start since the request.
func responseStartMs(t model.Thread) int64 {
	start := t.StartedAtMs
	for i := len(t.Messages) - 1; i >= 0 && t.Messages[i].Role != "user"; i-- {
		if s := t.Messages[i].StartedAtMs; s > 0 && s < start {
			start = s
		}
	}
	return start
}

var (
	reconnectAttempt = regexp.MustCompile(`\b\d+\s*/\s*\d+\b`)
	reconnectPrefix  = regexp.MustCompile(`(?i)^reconnecting(?:\.{3}|…)?(?:\s+\d+\s*/\s*\d+)?\s*(?:[:·—-]\s*)?`)
)

// Retry status is also understood by older desktop and phone versions: it
// travels in the existing thread metadata, including updates with no text.
func ThreadReconnectLabel(t model.Thread) string {
	if !t.Busy || !strings.HasPrefix(t.Status, "Retrying: ") {
		return ""
	}
	label := tr("Reconnecting…")
	if attempt := reconnectAttempt.FindString(t.Status); attempt != "" {
		label += " " + strings.ReplaceAll(attempt, " ", "")
	}
	return label
}

// ThreadReconnectTiming formats either the remaining countdown until the next
// retry attempt (when a retry delay was reported) or the elapsed wait time of
// the current reconnect attempt.
func ThreadReconnectTiming(t model.Thread, now time.Time) string {
	if !t.Busy || !strings.HasPrefix(t.Status, "Retrying: ") {
		return ""
	}
	nowMs := now.UnixMilli()
	if t.ReconnectNextAtMs > 0 {
		if rem := t.ReconnectNextAtMs - nowMs; rem > 0 {
			secs := (rem + 999) / 1000
			return FormatElapsed(secs * 1000)
		}
	}
	if t.ReconnectSinceMs > 0 {
		if elapsed := nowMs - t.ReconnectSinceMs; elapsed >= 1000 {
			return FormatElapsed(elapsed)
		}
	}
	return ""
}

// ThreadReconnectDetail extracts the underlying error reason from a retrying
// thread status without repeating the "Reconnecting... N/M" prefix.
func ThreadReconnectDetail(t model.Thread) string {
	if !t.Busy || !strings.HasPrefix(t.Status, "Retrying: ") {
		return ""
	}
	detail := strings.TrimSpace(strings.TrimPrefix(t.Status, "Retrying: "))
	detail = strings.TrimSpace(reconnectPrefix.ReplaceAllString(detail, ""))
	if strings.HasPrefix(detail, "(") && strings.HasSuffix(detail, ")") && strings.Count(detail, "(") == 1 && strings.Count(detail, ")") == 1 {
		detail = strings.TrimSpace(detail[1 : len(detail)-1])
	}
	return detail
}

// Group only consecutive activities; commentary and answers retain their order.
type ActivityRun struct {
	ID       int
	Activity bool
	Messages []model.Message
}

func ActivityRuns(messages []model.Message) []ActivityRun {
	var runs []ActivityRun
	for _, m := range messages {
		activity := (m.Role == "tool" || m.Role == "activity") && !IsDelegationCall(m)
		if !activity || len(runs) == 0 || !runs[len(runs)-1].Activity {
			runs = append(runs, ActivityRun{ID: m.ID, Activity: activity})
		}
		runs[len(runs)-1].Messages = append(runs[len(runs)-1].Messages, m)
	}
	return runs
}

// Protocol timestamps are seconds; durationMs preserves sub-second precision.
// Missing timestamps in older rollouts remain unknown rather than using now.
func ResetTurnOutput(t *model.Thread) {
	t.TurnOutputTokens = nil
	t.TurnOutputBaseline = nil
	t.ClaudeOutputTokens = nil
	t.ClaudeMessageID = ""
	if t.Usage != nil && t.Usage.Total.OutputTokens != nil {
		t.TurnOutputBaseline = new(*t.Usage.Total.OutputTokens)
	}
}

func ThreadTokenRateLabel(t model.Thread, elapsedMs int64) string {
	if !t.Busy || t.TurnOutputTokens == nil || elapsedMs <= 0 {
		return ""
	}
	return fmt.Sprintf("%.1f tokens/s", float64(*t.TurnOutputTokens)*1000/float64(elapsedMs))
}

// Named agent titles take precedence over a first-request preview. Retain the
// existing title when a partial server response has neither.
func ConversationTitle(name, preview, existing string) string {
	return chattext.ClippedTitle(textutil.FirstNonEmpty(
		chattext.ClippedTitle(name),
		conversationPreviewTitle(preview),
		conversationPreviewTitle(existing),
		"Untitled thread",
	))
}

func conversationPreviewTitle(preview string) string {
	preview = memory.StripContextPreview(preview)
	if title := model.ClippedThreadMentionTitle(preview); title != "" {
		return chattext.ClippedTitle(title)
	}
	return chattext.ClippedTitle(chattext.ReferenceTitle(preview))
}

// ActivityIcon resolves a concrete Tabler icon for an activity message across
// Claude Code, Codex, Pi, and generic providers.
func ActivityIcon(m model.Message) string {
	switch strings.ToLower(m.Kind) {
	case "claudetool":
		if _, ok := ToolCall(m); ok {
			return mcpActivityIcon(m, "")
		}
		name, input := chattext.ToolCall(m)
		switch name {
		case "Bash":
			if cmd := chattext.InputString(input, "command"); cmd != "" {
				if icon := CommandIcon(cmd); icon != "" {
					return icon
				}
			}
			return "terminal-2"
		case "Read", "NotebookRead":
			return fileReadIcon(chattext.InputString(input, "file_path", "notebook_path", "path"))
		case "Edit", "MultiEdit", "Write", "NotebookEdit":
			return "edit"
		case "Grep":
			return "search"
		case "Glob", "LS":
			return "folder"
		case "WebFetch", "WebSearch":
			return "globe"
		case "Skill":
			return "book"
		case "TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet":
			return "list-check"
		case "Task", "Agent":
			return "stack-2"
		}
		return MessageIcon(m.Kind)
	case "commandexecution":
		if m.Item != nil && len(m.Item.CommandActions) > 0 {
			a := m.Item.CommandActions[0]
			switch a.Type {
			case "read":
				return fileReadIcon(textutil.FirstNonEmpty(a.Path, a.Name))
			case "search":
				return "search"
			case "listFiles":
				return "folder"
			}
		}
		if m.Item != nil && m.Item.Command != "" {
			if icon := CommandIcon(m.Item.Command); icon != "" {
				return icon
			}
		}
		return "terminal-2"
	case "mcptoolcall", "dynamictoolcall":
		return mcpActivityIcon(m, "")
	default:
		return MessageIcon(m.Kind)
	}
}

func tr(s string) string { return locales.T(s) }

// WithoutBotIntro drops legacy Bot intro/charter blocks appended to user
// messages in conversations written before the Bot feature was removed.
func WithoutBotIntro(text string) string {
	for _, marker := range []string{"\n\n[Miya, sent once] ", "\n\n[Miya] In this conversation you are the Bot named "} {
		if i := strings.Index(text, marker); i >= 0 {
			text = text[:i]
		}
	}
	return text
}
