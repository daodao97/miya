package mobile

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop"
	"miya/internal/desktop/control"
	"miya/internal/interaction"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/textutil"
	"miya/internal/uiruntime"
)

type MobileDesktopApproval struct {
	ID      json.RawMessage
	Version string
}

// Only the service's resolution of this exact approval closes its control page.
// A disappearing window, wrong password or another approval cannot do so.
func (m *App) CloseResolvedDesktopControl(approvals []interaction.Request) {
	ref := m.DesktopApproval
	if len(ref.ID) == 0 {
		return
	}
	for _, a := range approvals {
		if textutil.SameJSON(a.ID, ref.ID) && phoneproto.ApprovalFingerprint(a) == ref.Version {
			return
		}
	}
	m.DesktopApproval = MobileDesktopApproval{}
	m.stopDesktopOpen()
	m.CloseDesktopPage(true)
}

func (m *App) openRemoteDesktop() {
	// A floating session returns to its page rather than opening another.
	if p := m.DesktopPage; p != nil && p.Floating && p.Phase != "ended" {
		m.DesktopRestore(p)
		return
	}
	m.openDesktopWindow(nil, desktop.Window{})
}

func (m *App) openDesktopWindow(approval *interaction.Request, window desktop.Window) {
	// Only one lease at a time: an approval takeover replaces a floating
	// session, and an ended floating window just goes away.
	if p := m.DesktopPage; p != nil && p.Floating && (approval != nil || p.Phase == "ended") {
		m.CloseDesktopPage(false)
	}
	// An approval takeover needs its conversation; the full desktop opened
	// from the menu does not, so a new conversation can open it too.
	if !m.Connected || m.Conn == nil || (approval != nil && m.Open == 0) || m.desktopUIOpen() || m.DesktopRequest != "" {
		return
	}
	if !m.State.DesktopControl {
		m.SendErr = tr("Update Miya on your Mac running macOS 14 or later, then wait for the background service to switch versions when idle")
		return
	}
	m.DesktopApproval = MobileDesktopApproval{}
	r := m.SubscribeRequest(m.Open)
	r.Op, r.Have = "desktop-open", nil
	if approval != nil {
		r.WindowOnly, r.WindowID, r.WindowPID = true, window.ID, window.PID
		r.Approval, r.ApprovalVersion = approval.ID, phoneproto.ApprovalFingerprint(*approval)
		m.DesktopApproval = MobileDesktopApproval{ID: approval.ID, Version: r.ApprovalVersion}
	} else {
		r.WindowPick = true
	}
	m.sendDesktopOpen(r)
}

func (m *App) sendDesktopOpen(r remote.Request) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		m.desktopOpenFailed(err.Error())
		return
	}
	id := hex.EncodeToString(raw[:])
	r.RequestID = id
	m.DesktopRequest, m.desktopOpening = id, r
	conn, gen := m.Conn, m.Generation
	send := m.desktopSend
	if send == nil {
		send = func(c *remote.Conn, r remote.Request) error { return c.Send(r) }
	}
	closing := m.DesktopClosing
	m.DesktopClosing = nil
	go func() {
		// Requests on one connection run in order: revoke earlier leases first.
		for _, token := range closing {
			_ = send(conn, remote.Request{Op: "desktop-close", DesktopToken: token})
		}
		if err := send(conn, r); err != nil {
			m.onMain(gen, func() {
				if m.DesktopRequest == id {
					m.desktopOpenFailed(err.Error())
				}
			})
		}
	}()
	m.desktopOpenTimer = time.AfterFunc(15*time.Second, func() {
		m.onMain(gen, func() {
			if m.DesktopRequest == id {
				m.desktopOpenFailed(tr("Remote desktop is not responding. Try again."))
			}
		})
	})
}

func (m *App) receiveDesktopControl(conn *remote.Conn, data json.RawMessage, message string) {
	var reply phoneproto.DesktopReply
	if json.Unmarshal(data, &reply) != nil {
		return
	}
	resuming := m.DesktopPage != nil && m.DesktopPage.suspended && m.DesktopPage.resuming
	if m.Conn != conn || reply.RequestID != m.DesktopRequest || m.DesktopRequest == "" || (m.desktopUIOpen() && !resuming) {
		if reply.Token != "" {
			SendDesktopClose(conn, reply.Token)
		}
		return
	}
	m.stopDesktopOpen()
	if message != "" {
		m.desktopOpenFailed(message)
		return
	}
	if len(reply.Token) != 64 {
		m.desktopOpenFailed(tr("Invalid remote desktop connection"))
		return
	}
	if resuming {
		m.reopenDesktopPage(conn, reply.Token)
	} else {
		m.openDesktopPage(conn, reply.Token)
	}
}

func (m *App) stopDesktopOpen() {
	if m.desktopOpenTimer != nil {
		m.desktopOpenTimer.Stop()
		m.desktopOpenTimer = nil
	}
	m.DesktopRequest = ""
}

func (m *App) desktopOpenFailed(message string) {
	m.stopDesktopOpen()
	if p := m.DesktopPage; p != nil && p.suspended {
		p.resuming, p.resumeBlocked = false, true
		m.DesktopStage(p, "paused", tr("Connection incomplete"), message, false)
	} else {
		m.DesktopApproval = MobileDesktopApproval{}
		m.SendErr = message
	}
}

// Human takeover is offered for every pending confirmation, including tools
// from external MCP servers. It never answers the original approval itself.
func (m *App) desktopControlAction(a interaction.Request) {
	if !m.State.DesktopControl || m.Open == 0 {
		return
	}
	// Tool-use consent has no desktop target. Previewing the foreground app
	// there leaks unrelated content and can bury the actual approval controls.
	if a.Kind() != interaction.DesktopControl {
		return
	}
	if m.State.DesktopWindows {
		m.desktopWindowPreview(a)
		return
	}
	m.pill("remote-desktop", tr("Open remote desktop"), false).Style(s.Width(s.Fill)).Disabled(!m.Connected || m.DesktopRequest != "" || m.desktopUIOpen()).OnClick(func() {
		defer m.Refresh()
		m.openRemoteDesktop()
	})
}

type MobileWindowPreview struct {
	RequestID     string
	Version       string
	Image         ui.ImageSource
	Window        desktop.Window
	Dialog        desktop.Dialog
	Message       string
	Loading       bool
	ActionPending bool
	actionRequest string
	expanded      bool
	Stale         bool
	ImageHash     [32]byte
}

func (m *App) requestWindowPreview(a interaction.Request) {
	if !m.Connected || m.Conn == nil {
		return
	}
	id := string(a.ID)
	old := m.DesktopPreviews[id]
	if old != nil && old.Version == phoneproto.ApprovalFingerprint(a) && (old.Loading || old.ActionPending) {
		return
	}
	if m.DesktopPreviews == nil {
		m.DesktopPreviews = map[string]*MobileWindowPreview{}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return
	}
	p := &MobileWindowPreview{RequestID: hex.EncodeToString(raw[:]), Version: phoneproto.ApprovalFingerprint(a), Loading: true}
	if old != nil && old.Version == p.Version {
		p.Image, p.Window, p.Dialog = old.Image, old.Window, old.Dialog
		p.expanded = old.expanded
		p.Stale, p.ImageHash = old.Stale, old.ImageHash
	}
	m.DesktopPreviews[id] = p
	r := m.ThreadRequest("desktop-preview", m.Open)
	r.RequestID, r.Approval, r.ApprovalVersion = p.RequestID, a.ID, p.Version
	r.WindowID, r.WindowPID = p.Window.ID, p.Window.PID
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(r); err != nil {
			m.onMain(gen, func() {
				m.FailWindowPreview(id, p, tr("Connection lost. Reconnect to retry the preview."))
			})
		}
	}()
	time.AfterFunc(12*time.Second, func() {
		m.onMain(gen, func() {
			if m.DesktopPreviews[id] == p && p.Loading {
				m.FailWindowPreview(id, p, tr("Window preview unavailable. Try again."))
			}
		})
	})
}

// Keep the last frame and geometry when a refresh fails. Failures pause
// polling until an explicit retry, so the card never cycles between an image,
// an empty error state and a loading state.
func (m *App) FailWindowPreview(id string, p *MobileWindowPreview, message string) {
	if m.DesktopPreviews[id] != p {
		return
	}
	p.Loading, p.Stale, p.Message = false, true, message
	uiruntime.Invalidate()
}

func (m *App) ReceiveWindowPreview(conn *remote.Conn, p control.Preview, image ui.ImageSource, message string) {
	if m.Conn != conn {
		return
	}
	current := m.DesktopPreviews[string(p.Approval)]
	if current == nil || current.RequestID != p.RequestID || !current.Loading {
		return
	}
	if message != "" || image == nil {
		m.FailWindowPreview(string(p.Approval), current, textutil.FirstNonEmpty(message, tr("Unable to load window preview. Try again.")))
		return
	}
	current.Loading, current.Stale, current.Message = false, false, ""
	hash := sha256.Sum256(p.Data)
	if current.Image == nil || hash != current.ImageHash {
		current.Image = image
		current.ImageHash = hash
	}
	if p.Window.ID != 0 {
		current.Window = p.Window
	}
	current.Dialog = p.Dialog
	for _, a := range m.State.Approvals {
		if textutil.SameJSON(a.ID, p.Approval) {
			m.scheduleWindowPreview(a, current)
			break
		}
	}
	uiruntime.Invalidate()
}

func (m *App) scheduleWindowPreview(a interaction.Request, p *MobileWindowPreview) {
	gen := m.Generation
	time.AfterFunc(2*time.Second, func() {
		m.onMain(gen, func() {
			if m.DesktopPreviews[string(a.ID)] != p || p.Stale || !m.Connected || m.Router().Path() != "/thread" && m.Router().Path() != "/approval" {
				return
			}
			th, _ := m.find(m.Open)
			if th.ServerID != a.ThreadID {
				return
			}
			if m.desktopUIOpen() || p.ActionPending {
				m.scheduleWindowPreview(a, p)
				return
			}
			m.requestWindowPreview(a)
		})
	})
}

func (m *App) pressWindowAction(a interaction.Request, p *MobileWindowPreview, action desktop.Action) {
	if p.Stale || p.ActionPending || !action.Enabled || m.Conn == nil {
		return
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return
	}
	p.ActionPending = true
	p.actionRequest = hex.EncodeToString(raw[:])
	p.Message = ""
	r := m.ThreadRequest("desktop-action", m.Open)
	r.RequestID, r.Approval, r.ApprovalVersion = p.actionRequest, a.ID, phoneproto.ApprovalFingerprint(a)
	r.WindowID, r.WindowPID, r.DesktopAction = p.Window.ID, p.Window.PID, action.ID
	conn, gen := m.Conn, m.Generation
	go func() {
		if err := conn.Send(r); err != nil {
			m.onMain(gen, func() {
				m.receiveWindowAction(conn, control.Preview{RequestID: r.RequestID, Approval: a.ID}, err.Error())
			})
		}
	}()
	time.AfterFunc(10*time.Second, func() {
		m.onMain(gen, func() {
			if m.DesktopPreviews[string(a.ID)] == p && p.ActionPending {
				p.ActionPending = false
				p.Message = tr("Permission result unconfirmed. Check the window state first.")
				uiruntime.Invalidate()
			}
		})
	})
}

func (m *App) receiveWindowAction(conn *remote.Conn, reply control.Preview, message string) {
	if m.Conn != conn {
		return
	}
	p := m.DesktopPreviews[string(reply.Approval)]
	if p == nil || p.actionRequest != reply.RequestID {
		return
	}
	p.ActionPending = false
	p.Message = message
	if message == "" {
		for _, a := range m.State.Approvals {
			if textutil.SameJSON(a.ID, reply.Approval) {
				m.requestWindowPreview(a)
				break
			}
		}
	}
	uiruntime.Invalidate()
}

func (m *App) desktopWindowPreview(a interaction.Request) {
	id := string(a.ID)
	p := m.DesktopPreviews[id]
	if m.Connected && (p == nil || p.Version != phoneproto.ApprovalFingerprint(a)) {
		m.requestWindowPreview(a)
		p = m.DesktopPreviews[id]
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p == nil {
		// TODO(mygo 1.0): .FontSize(m.Font(16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(a.Reason).Style(s.FontSize(m.Font(16)), s.FontWeight(600))
		// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(tr("Connect to your computer to preview the permission window")).Style(s.FontSize(m.Font(13)), s.TextColor(m.Pal.muted))
		return
	}
	blocked := !m.Connected || m.DesktopRequest != "" || m.desktopUIOpen()
	takeoverBlocked := !m.Connected || m.DesktopRequest != "" || m.FilesCancel != nil || m.DesktopPage != nil && !m.DesktopPage.Floating
	// TODO(mygo 1.0): .FontSize(m.Font(17)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(textutil.FirstNonEmpty(p.Dialog.Title, a.Reason, p.Window.Title)).Style(s.FontSize(m.Font(17)), s.FontWeight(600), s.LineHeight(1.4), s.MaxLines(2))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p.Dialog.Message != "" {
		if p.expanded {
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(144)).Children(func() {
				// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(p.Dialog.Message).Style(s.FontSize(m.Font(14)), s.LineHeight(1.45)).Selectable()
			})
		} else {
			// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(p.Dialog.Message).Style(s.Width(s.Fill), s.FontSize(m.Font(14)), s.TextColor(m.Pal.muted), s.LineHeight(1.45), s.MaxLines(3))
		}
		if len([]rune(p.Dialog.Message)) > 100 {
			label := tr("Full description")
			if p.expanded {
				label = tr("Collapse description")
			}
			// TODO(mygo 1.0): this handler changes p.expanded, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			m.pill("window-details", label, false).OnClick(func() {
				defer m.Refresh()
				p.expanded = !p.expanded
			})
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p.Image != nil {
		// TODO(mygo 1.0): phoneCard no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): .Background(m.Pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		button := m.phoneCard().Style(s.Direction(s.Vertical), s.Width(s.Fill), s.Padding(8), s.Background(m.Pal.Bg)).Label(tr("Control permission window")).Disabled(takeoverBlocked)
		button.Children(func() {
			w, h := ui.ImageSize(p.Image)
			ratio := float32(1.5)
			if w > 0 && h > 0 {
				ratio = w / h
			}
			ui.Image(func() ui.ImageSource { return p.Image }).Fit(ui.Contain).Style(s.Width(s.Fill), s.AspectRatio(ratio), s.MaxHeight(260))
		})
		button.OnClick(func() {
			defer m.Refresh()
			m.openDesktopWindow(&a, p.Window)
		})
	} else {
		message := p.Message
		if p.Loading {
			message = tr("Opening permission window preview…")
		}
		// TODO(mygo 1.0): .Background(m.Pal.Bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Height(200), s.Padding(16), s.Background(m.Pal.Bg), s.Radius(12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(message).Style(s.FontSize(m.Font(13)), s.TextColor(m.Pal.muted), s.TextAlign(s.Center), s.MaxLines(3))
		})
	}
	status := tr("Tap the preview to control the target window")
	needsInput := false
	for _, action := range p.Dialog.Actions {
		if !action.Cancel && !action.Enabled {
			needsInput = true
			status = tr("Enter the required information before allowing access")
			break
		}
	}
	if p.Stale {
		status = tr("Preview paused")
		if p.Image != nil {
			status += tr(", showing the last image")
		}
	}
	// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(status).Style(s.FontSize(m.Font(12)), s.TextColor(m.Pal.muted), s.MaxLines(1))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(p.Dialog.Actions) > 0 {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.End), s.Gap(8)).Children(func() {
			if needsInput {
				m.ApprovalButton("fill-authorization", tr("Enter permission details"), true, takeoverBlocked || p.ActionPending).OnClick(func() {
					defer m.Refresh()
					m.openDesktopWindow(&a, p.Window)
				})
			}
			for _, action := range p.Dialog.Actions {
				primary := action.Default && !action.Cancel
				if !action.Cancel && !action.Enabled {
					continue // Offer the input entry until the native action is enabled.
				}
				m.ApprovalButton(action.ID, action.Label, primary, blocked || p.Stale || !action.Enabled || p.ActionPending).OnClick(func() {
					defer m.Refresh()
					m.pressWindowAction(a, p, action)
				})
			}
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p.Stale {
		if p.Image != nil {
			// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(m.Pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(p.Message).Style(s.FontSize(m.Font(13)), s.TextColor(m.Pal.muted), s.MinHeight(38), s.MaxLines(2))
		}
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			m.pill("retry-preview", tr("Retry preview"), false).Style(s.Grow(1)).Disabled(blocked || p.Loading).OnClick(func() {
				defer m.Refresh()
				m.requestWindowPreview(a)
			})
			m.pill("open-window", tr("Open permission window"), false).Style(s.Grow(1)).Disabled(takeoverBlocked).OnClick(func() {
				defer m.Refresh()
				m.openDesktopWindow(&a, p.Window)
			})
		})
	}
}
