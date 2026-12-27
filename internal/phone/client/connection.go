package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/desktop/control"
	"miya/internal/icloudsync"
	"miya/internal/notification"
	"miya/internal/phone/desktopview"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/service/workspaces"
	"miya/internal/thumbnail"
)

func (m *Client) Run(ctx context.Context, gen int, link string, wake <-chan struct{}) {
	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			m.onMain(gen, func() {
				m.RetryAt, m.RetryError = time.Time{}, ""
				m.Status = tr("Reconnecting to desktop…")
			})
		}
		dial := m.DialDesktop
		if dial == nil {
			opts := m.route.options()
			dial = func(ctx context.Context, raw string) (*remote.Conn, error) {
				return remote.ConnectWithOptions(ctx, raw, opts)
			}
		}
		var conn *remote.Conn
		var err error
		if m.PrepareNetwork != nil {
			err = m.PrepareNetwork(ctx, remote.RelayURL(link))
		}
		if err == nil {
			conn, err = dial(ctx, link)
		}
		if err == nil {
			if ctx.Err() != nil {
				conn.Close()
				return
			}
			stopClose := context.AfterFunc(ctx, func() { conn.Close() })
			var greeted bool
			greeted, err = m.read(gen, conn)
			stopClose()
			conn.Close()
			if greeted {
				attempt = 0
			}
		}
		if ctx.Err() != nil {
			return
		}
		delay := min(time.Second<<min(attempt, 4), 15*time.Second)
		if errors.Is(err, ErrIncompatible) {
			delay = 15 * time.Second
		}
		message := fmt.Sprintf(tr("Disconnected. Retrying in %d seconds."), int(delay.Seconds()))
		if err != nil {
			message += ": " + err.Error()
		}
		retryAt := time.Now().Add(delay)
		retryError := ""
		if err != nil {
			retryError = err.Error()
		}
		m.onMain(gen, func() {
			m.cancelLANProbe()
			m.InterruptTranslations()
			m.interruptFeatureRequests()
			m.interruptApprovals()
			m.suspendDesktopPage()
			m.stopDesktopOpen()
			m.DesktopPreviews = nil
			m.Conn, m.Connected, m.Status = nil, false, message

			m.RetryAt, m.RetryError = retryAt, retryError
			m.interruptPendingSend(true)
		})
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-wake:
			// Someone needs the desktop now: a send, or a network that came back.
			timer.Stop()
		}
	}
}

func (m *Client) read(gen int, conn *remote.Conn) (greeted bool, err error) {
	for {
		// The desktop sends at least a ping every 15 seconds.
		conn.SetReadDeadline(time.Now().Add(45 * time.Second))
		var f remote.Frame
		if err := conn.Receive(&f); err != nil {
			return greeted, err
		}
		if f.Seq > 0 {
			seq := f.Seq
			m.onMain(gen, func() {
				if m.Conn == conn && seq > m.lastRecvSeq {
					m.lastRecvSeq = seq
				}
			})
		}
		switch f.Type {
		case "hello":
			if f.Version != remote.ProtocolVersion {
				return greeted, ErrIncompatible
			}
			greeted = true
			if err := conn.EnableAttachments(f.AttachmentToken); err != nil {
				return greeted, err
			}
			conn.DecompressReceives()
			host := f.Host
			pingReply := f.PingReply
			echoUDP := f.EchoUDP
			desktopUDP := f.DesktopUDP
			serverSessionID := f.SessionID
			updatedLink := f.UpdatedLink
			lanAddrs := remote.NormalizeLANAddrs(f.LANAddrs)
			m.route.recordConnected(conn.Transport(), lanAddrs)
			conn.StartPathHealthMonitor(echoUDP, func() { go conn.Close() })
			m.onMain(gen, func() {
				m.Host, m.Connected, m.pingReply, m.desktopUDP, m.Status, m.Error = host, true, pingReply, desktopUDP, "", ""
				m.clearDisconnectedSendError()
				if updatedLink != "" && updatedLink != m.Link {
					if oldID, e1 := workspaces.IDFromLink(m.Link); e1 == nil {
						if newID, e2 := workspaces.IDFromLink(updatedLink); e2 == nil && oldID == newID {
							m.Link = updatedLink
						}
					}
				}
				item, _ := m.Desktops.Remember(m.Link, host)
				m.Desktops.Active = item.ID
				if len(lanAddrs) > 0 {
					m.Desktops.SetLANAddrs(m.Link, lanAddrs)
					linkCopy, nameCopy, addrsCopy := m.Link, m.DesktopName(), append([]string(nil), lanAddrs...)
					go func() { _ = icloudsync.PublishDesktop(linkCopy, nameCopy, addrsCopy) }()
				}
				m.SaveDesktops()
				m.RetryAt, m.RetryError = time.Time{}, ""
				m.Conn = conn
				m.pendingRetry = nil
				m.CompletionRead = notification.DesktopRead{}
				m.CompletionReceived = notification.DesktopRead{}
				m.PreviewPaths, m.PreviewRetries = nil, nil
				canAttemptResume := serverSessionID != "" && m.resumeSessionID != "" && m.resumeDesktop == m.Link
				if canAttemptResume {
					m.resumingSession = true
					resumeReq := remote.Request{
						Op:         "resume",
						SessionID:  m.resumeSessionID,
						ResumeSeq:  m.lastRecvSeq,
						StateDelta: true,
					}
					go m.write(conn, resumeReq)
				} else {
					m.resumingSession = false
					m.resumeSessionID = serverSessionID
					m.resumeDesktop = m.Link
					m.lastRecvSeq = 0
					if serverSessionID != "" {
						go m.write(conn, remote.Request{Op: "capabilities", StateDelta: true})
					}
					if m.Open != 0 {
						r := m.SubscribeRequest(m.Open)
						go m.write(conn, r)
					}
					m.BadgeRevision = 0
				}
				m.startLANUpgradeWatch(gen, conn)
			})
		case "resumed":
			sid, seq, resumeErr := f.SessionID, f.Seq, f.Error
			m.onMain(gen, func() {
				if m.Conn != conn {
					return
				}
				m.resumingSession = false
				if resumeErr == "" && sid != "" {
					m.resumeSessionID = sid
					m.resumeDesktop = m.Link
					if seq > m.lastRecvSeq {
						m.lastRecvSeq = seq
					}
					if m.Open != 0 {
						r := m.SubscribeRequest(m.Open)
						go m.write(conn, r)
					}
					m.resumeDesktopPage()
				} else {
					m.resumeSessionID = sid
					m.resumeDesktop = m.Link
					m.lastRecvSeq = 0
					go m.write(conn, remote.Request{Op: "resync", StateDelta: true})
					if m.Open != 0 {
						r := m.SubscribeRequest(m.Open)
						go m.write(conn, r)
					}
				}
				m.resumePendingSend()
			})
		case "pong":
			// Keepalive reply; read deadline already refreshed.
		case "action":
			frame := f
			m.onMain(gen, func() {
				m.receiveAction(frame)
			})
		case "sent", "send-receipt":
			frame := f
			m.onMain(gen, func() {
				if m.Conn == conn {
					m.ReceiveSendFrame(frame)
				}
			})
		case "push", "activity":
			message := f.Error
			m.onMain(gen, func() {
				if m.OnPushResult != nil {
					m.OnPushResult(message)
				}
				if message == "" {
					m.readPending = nil
					m.markOpenRead()
				}
			})
		case "notice":
			var n notification.LiveMessage
			if json.Unmarshal(f.Data, &n) == nil {
				m.onMain(gen, func() {
					if m.OnLiveNotification != nil {
						m.OnLiveNotification(n)
					}
				})
			}
		case "read":
			var n notification.PhoneState
			if json.Unmarshal(f.Data, &n) == nil {
				m.onMain(gen, func() { m.ApplyNotifications(n) })
			}
		case "state":
			var s phoneproto.State
			if json.Unmarshal(f.Data, &s) == nil {
				m.onMain(gen, func() {
					m.ApplyPhoneState(s)
				})
			}
		case "state-delta":
			raw := append([]byte(nil), f.Data...)
			m.onMain(gen, func() {
				if next, derr := phoneproto.ApplyStateDelta(m.State, raw); derr == nil {
					m.ApplyPhoneState(next)
				} else if m.Conn == conn {
					go m.write(conn, remote.Request{Op: "resync", StateDelta: true})
				}
			})
		case "thread":
			var d phoneproto.ThreadDelta
			if json.Unmarshal(f.Data, &d) == nil {
				id := f.Thread
				m.onMain(gen, func() {
					m.ReceiveThread(id, d)
				})
			}
		case "image":
			var preview thumbnail.Image
			if json.Unmarshal(f.Data, &preview) == nil {
				if f.Error != "" {
					m.onMain(gen, func() { m.RetryImage(preview.Source, conn) })
					continue
				}
				if f.Attachment != "" {
					id := f.Attachment
					go func() {
						data, err := conn.ReadAttachment(conn.Context(), id)
						if err != nil {
							m.onMain(gen, func() { m.RetryImage(preview.Source, conn) })
							return
						}
						preview.Data = data
						m.onMain(gen, func() {
							if m.Conn == conn {
								m.ReceiveImage(preview)
							}
						})
					}()
				} else {
					m.onMain(gen, func() { m.ReceiveImage(preview) })
				}
			}
		case "commands":
			var pc phoneproto.Commands
			if json.Unmarshal(f.Data, &pc) == nil {
				m.onMain(gen, func() {
					if m.Commands == nil {
						m.Commands = map[string][]model.ComposerChoice{}
					}
					if pc.Commands == nil {
						pc.Commands = []model.ComposerChoice{}
					}
					if pc.Agent == "" {
						pc.Agent = agentmeta.LegacyCommandAgent()
					}
					m.Commands[agent.CommandKey(pc.Agent, pc.Project)] = pc.Commands
				})
			}
		case "responded":
			var result phoneproto.ApprovalReply
			if json.Unmarshal(f.Data, &result) == nil {
				m.onMain(gen, func() {
					if m.Conn == conn {
						m.ApprovalAnswered(result.ID, f.Error)
					}
				})
			}
		case "memory", "automations", "automation-webhook", "automation-briefing", "automation-review", "automation-run", "automation-draft", "automation-create", "collaboration", "bots":
			m.onMain(gen, func() {
				if m.Conn == conn {
					m.ReceiveFeatureFrame(f)
				}
			})
		case "translate":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveTranslation(data, message) })
		case "translation-lookup":
			data := f.Data
			m.onMain(gen, func() { m.ReceiveTranslationLookup(data) })
		case "project-git":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveProjectGit(conn, data, message) })
		case "agent-ui":
			m.ReceiveAgentUI(f.Data)
		case "desktop-voice":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.ReceiveDesktopVoice(conn, data, message) })
		case "desktop-open":
			data, message := f.Data, f.Error
			m.onMain(gen, func() { m.receiveDesktopControl(conn, data, message) })
		case "desktop-preview":
			var p control.Preview
			if json.Unmarshal(f.Data, &p) == nil {
				image, _ := desktopview.DecodeImage(p.Data)
				message := f.Error
				m.onMain(gen, func() { m.ReceiveWindowPreview(conn, p, image, message) })
			}
		case "desktop-action":
			var p control.Preview
			if json.Unmarshal(f.Data, &p) == nil {
				message := f.Error
				m.onMain(gen, func() { m.receiveWindowAction(conn, p, message) })
			}
		}
	}
}
