package controller

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"miya/internal/agent/extensions"
	"miya/internal/appdir"
	"miya/internal/async"
	"miya/internal/chat/model"
	"miya/internal/desktop/control"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
)

type desktopVoiceSession struct {
	token       string
	threadID    int
	agent       string
	profileID   string
	prompt      string
	lastError   string
	attachments []string
	revision    uint64
}

// DesktopVoiceWorkspace returns the internal workspace directory used for
// ephemeral desktop voice-control conversations.
func DesktopVoiceWorkspace() string {
	return filepath.Join(appdir.Dir(), "desktop-voice")
}

func isDesktopVoiceWorkspace(path string) bool {
	if path == "" {
		return false
	}
	return filepath.Clean(path) == filepath.Clean(DesktopVoiceWorkspace())
}

func isDesktopVoiceControlServer(name string) bool {
	return strings.EqualFold(name, "ucu") || strings.EqualFold(name, extensions.Cua)
}

func (c *Controller) desktopVoiceControlAgents() map[string][]string {
	if c.DesktopVoiceCuaAgents != nil {
		out := map[string][]string{}
		for _, id := range c.DesktopVoiceCuaAgents() {
			out[id] = []string{"ucu"}
		}
		return out
	}
	list := extensions.Scan()
	out := map[string][]string{}
	for _, row := range list.Servers {
		if !isDesktopVoiceControlServer(row.Name) {
			continue
		}
		for _, id := range extensions.Agents {
			if row.Cells[id].On {
				out[id] = append(out[id], row.Name)
			}
		}
	}
	return out
}

func hasDesktopTool(tools []string, want string) bool {
	for _, name := range tools {
		if strings.EqualFold(name, want) {
			return true
		}
	}
	return false
}

func (c *Controller) selectDesktopVoiceAgent(controlAgents map[string][]string) (string, string, []string, error) {
	if len(controlAgents) == 0 {
		return "", "", nil, errors.New("Enable UCU or Cua Driver in desktop Settings → Extensions to use voice desktop control.")
	}
	available := c.AvailableAgents()
	if len(available) == 0 {
		return "", "", nil, errors.New(tr("Sign in to an agent"))
	}
	preferred := c.newConversationAgent()
	chosen := ""
	if preferred != "" && slices.Contains(available, preferred) && len(controlAgents[preferred]) > 0 {
		chosen = preferred
	}
	// Prefer an available agent with UCU enabled (background operation), then
	// any other available agent with a desktop control MCP server enabled.
	if chosen == "" {
		for _, id := range available {
			if hasDesktopTool(controlAgents[id], "ucu") {
				chosen = id
				break
			}
		}
	}
	if chosen == "" {
		for _, id := range available {
			if len(controlAgents[id]) > 0 {
				chosen = id
				break
			}
		}
	}
	if chosen == "" {
		return "", "", nil, errors.New("Enable UCU or Cua Driver for a signed-in agent in desktop Settings → Extensions to use voice desktop control.")
	}
	profileID := ""
	if len(c.Profiles.Profiles) > 0 {
		profileID = c.DefaultProfileID(chosen)
	}
	return chosen, profileID, controlAgents[chosen], nil
}

func saveDesktopVoiceCapture(data []byte) (string, error) {
	if len(data) == 0 {
		return "", nil
	}
	dir := DesktopVoiceWorkspace()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ext := ".jpg"
	if bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		ext = ".png"
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "capture-"+hex.EncodeToString(raw[:])+ext)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func formatDesktopVoiceTurnNote(snap control.LeaseSnapshot, tools []string) string {
	var b strings.Builder
	b.WriteString("This is a temporary Mac desktop voice-control session driven from the user's paired phone.\n")
	switch {
	case snap.Window != nil && (snap.Window.ID != 0 || snap.Window.PID != 0):
		label := textutil.FirstNonEmpty(snap.Window.App, snap.Window.BundleID, "focused window")
		if snap.Window.Title != "" {
			label += " — " + snap.Window.Title
		}
		fmt.Fprintf(&b, "The attached screenshot shows the currently viewed window (%s).\n", label)
	case snap.Display != nil:
		name := textutil.FirstNonEmpty(snap.Display.Name, "selected display")
		if snap.Virtual {
			fmt.Fprintf(&b, "The attached screenshot shows the phone's virtual display (%s, %dx%d).\n", name, snap.Display.Width, snap.Display.Height)
		} else {
			fmt.Fprintf(&b, "The attached screenshot shows display %s (%dx%d).\n", name, snap.Display.Width, snap.Display.Height)
		}
	default:
		b.WriteString("The attached screenshot shows the current Mac desktop.\n")
	}
	switch {
	case hasDesktopTool(tools, "ucu"):
		b.WriteString("Carry out the user's spoken instruction directly on this Mac using the UCU MCP tools (preferring background window actions unless foreground input is needed). ")
	case hasDesktopTool(tools, extensions.Cua):
		b.WriteString("Carry out the user's spoken instruction directly on this Mac using the Cua Driver MCP tools. ")
	default:
		b.WriteString("Carry out the user's spoken instruction directly on this Mac using your desktop control MCP tools (such as UCU or Cua Driver). ")
	}
	b.WriteString("Keep routine UI actions quiet and respond briefly with the outcome or a short clarifying question if blocked. ")
	b.WriteString("Never enter passwords, complete purchases, or perform destructive actions without confirmation; if a login, CAPTCHA, or macOS authorization dialog requires the user, call request_desktop_control.")
	return b.String()
}

func desktopVoiceLatestReply(t model.Thread) string {
	lastUser := -1
	for i := len(t.Messages) - 1; i >= 0; i-- {
		if t.Messages[i].Role == "user" {
			lastUser = i
			break
		}
	}
	for i := len(t.Messages) - 1; i > lastUser; i-- {
		m := t.Messages[i]
		if m.Role != "assistant" || m.Kind == "activity" {
			continue
		}
		if text := strings.TrimSpace(m.Content); text != "" {
			return text
		}
	}
	return ""
}

// DesktopVoiceSnapshot returns the current wire state for token's ephemeral
// desktop voice session. Must be called on the controller main thread.
func (c *Controller) DesktopVoiceSnapshot(token string) phoneproto.DesktopVoiceState {
	if token == "" {
		return phoneproto.DesktopVoiceState{}
	}
	dv := c.desktopVoice
	if dv == nil || dv.token != token {
		return phoneproto.DesktopVoiceState{Token: token}
	}
	st := phoneproto.DesktopVoiceState{
		Token:    token,
		Agent:    dv.agent,
		Prompt:   dv.prompt,
		Error:    dv.lastError,
		Revision: dv.revision,
	}
	t := c.ThreadWithID(dv.threadID)
	if t.ID == 0 {
		return st
	}
	st.Active = true
	st.Running = t.Busy || t.Loading
	st.Stopping = t.Busy && t.StopRequested
	if st.Running {
		st.Status = textutil.FirstNonEmpty(t.LiveOperation, t.Status)
	} else if t.StoppedByUser() {
		st.Status = model.StatusStopped
	}
	st.Reply = desktopVoiceLatestReply(t)
	if t.ServerID != "" {
		for _, a := range c.Approvals() {
			if a.ThreadID == t.ServerID {
				copy := a
				st.Approval = &copy
				break
			}
		}
	}
	return st
}

// handleDesktopVoice runs off the main thread in phoneSession's worker,
// captures the current Mac frame, and submits/steers the ephemeral session.
func (c *Controller) handleDesktopVoice(ctx context.Context, r remote.Request) remote.Frame {
	reply := func(st phoneproto.DesktopVoiceState, errMsg string) remote.Frame {
		st.Token = r.DesktopToken
		st.RequestID = r.RequestID
		if errMsg != "" {
			st.Error = errMsg
		}
		data, _ := json.Marshal(st)
		return remote.Frame{Type: "desktop-voice", RequestID: r.RequestID, Data: data, Error: errMsg}
	}
	text := strings.TrimSpace(r.Text)
	if r.DesktopToken == "" {
		return reply(phoneproto.DesktopVoiceState{}, "Remote control ended")
	}
	if text == "" {
		return reply(phoneproto.DesktopVoiceState{}, "Voice command is empty")
	}
	srv := c.desktopControls()
	if !srv.Holds(r.DesktopToken) {
		return reply(phoneproto.DesktopVoiceState{}, "Remote control ended")
	}

	// Scan desktop control MCP config (UCU / Cua Driver) and capture screenshot
	// off the main thread.
	controlAgents := c.desktopVoiceControlAgents()
	snap, snapErr := srv.CaptureLeaseSnapshot(ctx, r.DesktopToken)
	if snapErr != nil {
		return reply(phoneproto.DesktopVoiceState{}, snapErr.Error())
	}
	imgPath, imgErr := saveDesktopVoiceCapture(snap.Image)
	if imgErr != nil {
		return reply(phoneproto.DesktopVoiceState{}, "Could not save desktop capture: "+imgErr.Error())
	}

	type submitOutcome struct {
		state phoneproto.DesktopVoiceState
		err   string
	}
	outcome, ok := async.OnMain(ctx, c.Dispatch, func() submitOutcome {
		if !srv.Holds(r.DesktopToken) {
			if imgPath != "" {
				_ = os.Remove(imgPath)
			}
			return submitOutcome{err: "Remote control ended"}
		}
		// Clean up any stale ephemeral session belonging to a prior lease.
		if c.desktopVoice != nil && c.desktopVoice.token != r.DesktopToken {
			c.CleanupDesktopVoice(c.desktopVoice.token)
		}
		var threadID int
		var agentID, profileID string
		var tools []string
		var existing model.Thread
		if dv := c.desktopVoice; dv != nil && dv.token == r.DesktopToken && dv.threadID != 0 {
			existing = c.ThreadWithID(dv.threadID)
			if existing.ID != 0 {
				threadID = existing.ID
				agentID = dv.agent
				profileID = dv.profileID
				tools = controlAgents[agentID]
			}
		}
		if threadID == 0 {
			var err error
			agentID, profileID, tools, err = c.selectDesktopVoiceAgent(controlAgents)
			if err != nil {
				if imgPath != "" {
					_ = os.Remove(imgPath)
				}
				return submitOutcome{err: err.Error()}
			}
			if err := os.MkdirAll(DesktopVoiceWorkspace(), 0o700); err != nil {
				if imgPath != "" {
					_ = os.Remove(imgPath)
				}
				return submitOutcome{err: err.Error()}
			}
		}
		turnNote := formatDesktopVoiceTurnNote(snap, tools)
		var attachments []string
		if imgPath != "" {
			attachments = []string{imgPath}
		}
		req := model.SendRequest{
			ThreadID:      threadID,
			Project:       DesktopVoiceWorkspace(),
			Agent:         agentID,
			ProfileID:     profileID,
			Text:          text,
			Attachments:   attachments,
			TurnNote:      turnNote,
			MemoryControl: true,
			Steer:         threadID != 0 && existing.Busy,
			Policy:        c.SelectedPermissionPolicy(),
		}
		id := c.Submit(req)
		if id == 0 {
			if imgPath != "" {
				_ = os.Remove(imgPath)
			}
			errMsg := textutil.FirstNonEmpty(c.LastSubmitError, "Desktop agent is not ready. Try again shortly.")
			if c.desktopVoice != nil && c.desktopVoice.token == r.DesktopToken {
				c.desktopVoice.lastError = errMsg
				c.desktopVoice.revision++
				return submitOutcome{state: c.DesktopVoiceSnapshot(r.DesktopToken), err: errMsg}
			}
			return submitOutcome{err: errMsg}
		}
		if c.desktopVoice == nil || c.desktopVoice.token != r.DesktopToken {
			c.desktopVoice = &desktopVoiceSession{token: r.DesktopToken}
		}
		c.desktopVoice.threadID = id
		c.desktopVoice.agent = agentID
		c.desktopVoice.profileID = profileID
		c.desktopVoice.prompt = text
		c.desktopVoice.lastError = ""
		c.desktopVoice.revision++
		if imgPath != "" {
			c.desktopVoice.attachments = append(c.desktopVoice.attachments, imgPath)
		}
		return submitOutcome{state: c.DesktopVoiceSnapshot(r.DesktopToken)}
	})
	if !ok {
		if imgPath != "" {
			_ = os.Remove(imgPath)
		}
		return reply(phoneproto.DesktopVoiceState{}, "Connection closed")
	}
	return reply(outcome.state, outcome.err)
}

// StopDesktopVoice stops the active ephemeral desktop voice turn for token.
// Must be called on the controller main thread.
func (c *Controller) StopDesktopVoice(token string) phoneproto.DesktopVoiceState {
	dv := c.desktopVoice
	if dv == nil || dv.token != token || dv.threadID == 0 {
		return c.DesktopVoiceSnapshot(token)
	}
	c.StopThread(dv.threadID)
	dv.revision++
	return c.DesktopVoiceSnapshot(token)
}

// CleanupDesktopVoice stops and deletes the ephemeral desktop voice session
// bound to token (or any session if token is empty) and removes its temporary
// screenshots. Must be called on the controller main thread.
func (c *Controller) CleanupDesktopVoice(token string) {
	dv := c.desktopVoice
	if dv == nil || (token != "" && dv.token != token) {
		return
	}
	c.desktopVoice = nil
	if dv.threadID != 0 {
		if t := c.ThreadWithID(dv.threadID); t.ID != 0 {
			if t.Busy {
				c.StopThread(t.ID)
			}
			c.DeleteThread(t)
		}
	}
	// Ensure no ephemeral thread lingers in ProjectCache even if a backend's
	// Delete is asynchronous or a no-op in tests.
	if c.ProjectCache != nil {
		ws := DesktopVoiceWorkspace()
		delete(c.ProjectCache, ws)
	}
	for _, path := range dv.attachments {
		_ = os.Remove(path)
	}
}

// desktopVoiceApprovalFor returns the pending approval for token's ephemeral
// session, if any.
func (c *Controller) desktopVoiceApprovalFor(token string) *interaction.Request {
	return c.DesktopVoiceSnapshot(token).Approval
}
