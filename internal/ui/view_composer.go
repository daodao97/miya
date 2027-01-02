package desktopui

import (
	"context"
	"fmt"
	"math"
	"mime"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent"
	"miya/internal/agent/profile"
	"miya/internal/appmodel"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	conversation "miya/internal/chat/view"
	"miya/internal/interaction"
	projectfiles "miya/internal/project/files"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (app *App) composerArea(mode composerMode) {

	cc := app.C
	cur := cc.Current()
	if cc.CurrentAgent() == "" {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(12)).Children(func() {
			widgets.Quiet().Children(func() { ui.Text(tr("Sign in to an agent")) }).OnClick(func() {
				app.openSettings(AccountSettingsTab)
			})
		})
		return
	}
	tiled := app.inTiledMode()
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
		col := ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10))
		if tiled {
			col.Style(s.Padding(4, 8, 8, 8), s.Gap(6))
		} else {
			col.Style(s.MaxWidth(app.ContentWidth()+56), s.Padding(0, 28, 10, 28))
		}
		col.Children(func() {
			type problemKey struct {
				msg       string
				reconnect bool
			}
			ui.DynamicOn(func() problemKey {
				app.track()
				msg, reconnect := cc.CurrentAgentControls().Problem()
				return problemKey{msg: msg, reconnect: reconnect}
			}, func(k problemKey) {
				if k.msg != "" {
					ui.Row().Key("problem").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), widgets.Reveal).Children(func() {
						widgets.MutedText(k.msg).Style(s.Grow(1)).Style(s.MinWidth(0))
						widgets.Quiet().Key("reconnect").Children(func() { ui.Text(tr("Reconnect")) }).OnClick(func() {
							defer app.Bump()
							if cc.State().Remote != nil && !cc.State().Remote.Connected() {
								cc.ReconnectService()
								return
							}
							if k.reconnect {
								cc.CurrentAgentControls().Reconnect()
							}
						})
					})
				}
			})
			ui.For(cc.State().Approvals, func(a interaction.Request) string { return a.ProfileID + ":" + string(a.ID) }, func(a interaction.Request) {
				ui.Column().Style(s.Width(s.Fill), widgets.Reveal).Children(func() {
					if a.Kind() == interaction.Questions {
						app.questionView(a)
						return
					}
					app.approvalView(a)
				})
			})
			app.queueView(cur.ID, mode.group)
			app.taskStatus(cur.ID)
			app.collaborationTasks()
			ui.Show(func() bool { return cc.Current().ReadOnly }, func() {
				cur := cc.Current()
				ui.Row().Key("read-only").Style(s.Align(s.Center), s.Padding(18), s.Gap(12), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(16)).Style(widgets.Reveal).Children(func() {
					widgets.Icon("lock", 18, widgets.Muted)
					ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
						ui.Text(tr("Open in another app")).Style(s.FontWeight(600))
						widgets.MutedText(tr("Close the conversation there before continuing here."))
					})
					widgets.Quiet().Key("retry-readonly").Disabled(cur.Loading).Children(func() { ui.Text(tr("Retry")) }).OnClick(func() {
						defer app.Bump()
						cc.Resume(cur, nil)
					})
				})
			}, func() { app.composerBox(mode) })
		})
	})
}

func (app *App) composerBox(mode composerMode) {

	cc := app.C
	tiled := app.inTiledMode()
	box := ui.Column().Style(s.Background(widgets.Panel), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(16), s.Padding(12, 14, 10, 14), s.Gap(8), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: s.RGBA(0, 0, 0, 0.04)})).Style(widgets.HoverColors)

	if tiled {
		box.Style(s.Background(widgets.Subtle), s.Radius(12), s.Padding(9, 10, 7, 10), s.Gap(6), s.MinWidth(0), s.Shadow(s.BoxShadow{}))
	} else if mode.im {
		box.Style(s.Padding(8, 10))
	}
	over := ui.NewSignal(false)
	// Show focus on the whole composer without changing the input bounds.
	// Inside a tiled pane the outer card already carries the focus border, so
	// keep the inner composer focus restrained to avoid double focus rings.
	if tiled {
		box.Style(
			s.FocusWithin(s.BorderColor(widgets.Border)),
			s.When(over, s.BorderColor(widgets.Accent), s.Background(widgets.Subtle)))
	} else {
		box.Style(
			s.FocusWithin(s.BorderColor(widgets.Border.Mix(widgets.Accent, 0.34)), s.Shadow(s.BoxShadow{Y: 2, Blur: 10, Spread: 0, Color: widgets.FocusShadow})),
			s.When(over, s.BorderColor(widgets.Accent), s.Background(widgets.Subtle), s.Shadow(s.BoxShadow{Y: 2, Blur: 10, Color: widgets.FocusShadow})))
	}
	drop := func(paths []string) {
		if current := cc.Current(); current.ReadOnly || current.Loading {
			return
		}
		cc.AddAttachments(paths)
		app.focusComposer = true
		app.Bump()
	}
	ui.Watch(func() bool {
		thread := cc.Current()
		return !thread.ReadOnly && !thread.Loading
	}, func(allowed, _ bool) {
		if allowed {
			box.OnFileDragOver(over.Set).OnFileDrop(drop)
		} else {
			over.Set(false)
			box.OnFileDragOver(nil).OnFileDrop(nil)
		}
	})
	box.Children(func() {
		attachments := cc.State().Attachments
		ui.Show(func() bool { return len(attachments()) > 0 }, func() {
			ui.Row().Key("attachments").Style(s.Wrap(true), s.Gap(8), s.Width(s.Fill), s.MinWidth(0)).Style(widgets.Reveal).Children(func() {
				ui.For(attachments, func(path string) string { return path }, app.attachmentPreview)
			})
		})
		var settings *ui.Signal[bool]
		if mode.im {
			settings = ui.NewSignal(false)
			// /model opens the same picker even when the toolbar is collapsed.
			ui.Show(func() bool {
				app.revSignal().Get()
				return settings.Get() || app.modelOpen
			}, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(2), widgets.Reveal).Children(app.composerSettings)
			})
		} else {
			app.composerInput(false)
		}
		toolRow := ui.Row().Style(s.Align(s.Center), s.Gap(2), s.MinWidth(0))
		if tiled {
			toolRow.Style(s.Height(24))
		}
		toolRow.Children(func() {
			attach := widgets.ToolButton("plus", tr("Add context")).Key("attach")
			if tiled {
				attach.Style(s.Width(24), s.Height(24), s.Padding(0), s.Radius(6))
			}
			attach.OnClick(func() {
				defer app.Bump()
				app.attachFiles()
			})
			if mode.im {
				if mode.mentions {
					mention := widgets.Quiet().Key("mention-bot").Label(tr("Mention assistant")).Tooltip(tr("Mention assistant")).Style(s.Height(30), s.Width(30), s.Justify(s.Center))
					mention.Disabled(func() bool { return cc.Current().Loading })
					mention.Children(func() { ui.Text("@").Style(s.FontSize(17), s.TextColor(widgets.Muted)) })
					mention.OnClick(app.mentionAssistant)
				}
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.PaddingX(6)).Children(func() { app.composerInput(true) })
				widgets.ToolButton("dots", tr("Model settings")).Key("bot-model-settings").Expanded(settings.Get).OnClick(func() {
					settings.Set(!settings.Peek())
					app.closeMenus()
				})
			} else {
				app.composerSettings()
			}
			ui.Dynamic(func() {
				app.track()
				cur := cc.Current()
				hasDraft := strings.TrimSpace(cc.State().Draft()) != "" || len(cc.State().Attachments()) > 0
				stopping := cur.Busy && !hasDraft
				label, symbol := tr("Send message"), "arrow-up"
				switch {
				case stopping:
					label, symbol = tr("Stop response"), "x"
				case cur.Busy:
					label = tr("Add to queue")
				}
				disabled := cur.ReadOnly || cur.TaskPending || !cc.BackendReady() || (!cur.Busy && (cur.Loading || !hasDraft))
				if cur.Busy && hasDraft && !mode.group && cur.AgentDevice.ID == "" && !app.threadAwaitsUser(cur) {
					q := widgets.Quiet().Key("steer-draft").Label(tr("Steer now")).Tooltip(platformShortcutText(tr("Insert message into the current turn · ⌘Enter")))
					q.Children(func() {
						widgets.Icon("arrow-up", 14, widgets.Muted)
						ui.Text(tr("Steer now"))
					})
					q.OnClick(func() {
						defer app.Bump()
						app.SendDraft(true)
					})
				}
				if !tiled && !mode.im {
					app.composerContextMeter(cur)
				}
				sendSize := float32(30)
				sendIcon := float32(16)
				if tiled {
					sendSize, sendIcon = 24, 13
				}
				send := ui.ButtonBase().Key("send").Style(s.Width(sendSize), s.Height(sendSize), s.Radius(sendSize/2), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer)).Label(label).Tooltip(label).Disabled(disabled)
				fg := widgets.OnAction
				switch {
				case disabled:
					fg = widgets.Muted
					send.Style(s.Background(widgets.Chosen), ui.LiveOpacity(0.5))
				case stopping:
					fg = widgets.Canvas
					send.Style(s.Background(widgets.Ink), s.Hover(s.Background(widgets.SendHover)), s.Pressed(s.Background(widgets.SendHover)))
				default:
					send.Style(s.Background(widgets.ActionFill), s.Hover(s.Background(widgets.ActionHover)), s.Pressed(s.Background(widgets.ActionPressed)))
				}
				send.Style(widgets.HoverColors)
				send.Children(func() {
					if stopping {
						ui.Box().Style(s.Width(10), s.Height(10), s.Radius(2.5), s.Background(fg))
					} else {
						widgets.Icon(symbol, sendIcon, fg)
					}
				})
				send.OnClick(func() {
					defer app.Bump()
					if stopping {
						cc.Stop()
					} else {
						app.send()
					}
				})
			})
		})
	})
}

func (app *App) composerSettings() {
	tiled := app.inTiledMode()
	if d := app.C.CurrentAgentDevice(); d.ID != "" {
		if app.C.Current().ID == 0 {
			app.pairedAgentLabel(d)
		} else {
			app.agentDevicePicker(false)
		}
		ui.Spacer()
	} else {
		if tiled {
			// In narrow tiled panes, keep compact icon controls (Agent &
			// Permissions) pinned first so they never clip away, while model
			// and effort labels shrink cleanly with ellipsis.
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(2), s.Overflow(s.Clip)).Children(func() {
				app.agentPicker()
				app.permissionsPicker()
				caps := app.C.CurrentAgentControls().Caps()
				if caps.Models {
					app.modelPicker()
				}
				if caps.Effort {
					app.effortPicker()
				}
			})
			return
		}
		app.agentPicker()
		app.profilePicker()
		ui.Spacer()
		app.permissionsPicker()
	}
	caps := app.C.CurrentAgentControls().Caps()
	if caps.Models {
		app.modelPicker()
	}
	if caps.Effort {
		app.effortPicker()
	}
}

func (app *App) mentionAssistant() {
	// Insert at the caret so adding a recipient keeps the rest of the draft.
	m := &app.Complete
	if m.Input.Doc == nil {
		return
	}
	a, z := m.Input.Doc.Selection()
	prefix := conversation.InlineThreadRaw(m.Input.Doc.Text().Slice(0, min(a, z)))
	insert := "@"
	if prefix != "" && !strings.HasSuffix(prefix, " ") && !strings.HasSuffix(prefix, "\n") {
		insert = " @"
	}
	value := m.Input.InsertText(insert)
	app.focusComposer = true
	m.editToken(app, value, len(prefix)+len(insert), true)
}

func (app *App) attachmentPreview(path string) {
	remove := func() { app.C.RemoveAttachment(path) }
	name := filepath.Base(path)
	if strings.HasPrefix(mime.TypeByExtension(filepath.Ext(path)), "image/") {
		var image func() ui.ImageSource
		if strings.HasPrefix(path, "miya-server:") {
			image = app.remoteImage(serverAttachmentSource(path)).preview()
		} else {
			image = conversation.FileImagePreview(func() string { return path })
		}
		ui.Box().Style(s.Width(160), s.Height(120), s.NoShrink(true)).Style(widgets.Reveal).Children(func() {
			ui.Image(image).Fit(ui.Cover).Style(s.Width(160), s.Height(120), s.Radius(8), s.Background(widgets.Bubble))
			bg := s.LightDark(s.RGBA(28, 28, 30, 0.86), s.RGBA(52, 52, 58, 0.94))
			bgHover := s.LightDark(s.RGBA(56, 56, 62, 0.92), s.RGBA(76, 76, 84, 0.96))
			x := ui.ButtonBase().Key("remove").Style(s.Position(s.Absolute), s.Top(-3), s.Right(-3), s.Width(20), s.Height(20), s.Radius(10), s.Justify(s.Center), s.Align(s.Center), s.Background(bg), s.BorderWidth(2), s.BorderColor(widgets.Canvas)).Label(tr("Remove attachment ") + name).Tooltip(tr("Remove attachment"))
			x.Style(s.Hover(s.Background(bgHover)))
			x.Style(widgets.HoverColors)
			x.Children(func() { widgets.Icon("x", 12, widgets.OnAction) })
			x.OnClick(remove)
		})
		return
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(4), s.MinWidth(0), s.Padding(4), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(8)).Style(widgets.Reveal).Children(func() {
		ui.Text(name).Style(s.MaxWidth(200), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(widgets.Muted), s.FontSize(11))
		x := widgets.Quiet().Key("remove").Style(s.Width(24), s.Height(24)).Style(s.PaddingX(3)).Style(s.Justify(s.Center)).Label(tr("Remove attachment ") + name).Tooltip(tr("Remove attachment"))
		x.Children(func() { widgets.Icon("x", 14, widgets.Muted) })
		x.OnClick(remove)
	})
}

// completion is the composer's menu of slash commands and project files.
type completion struct {
	Input      conversation.InlineThreadInput
	Open       bool
	botsOnly   bool
	Choices    []model.ComposerChoice
	selected   int
	state      string
	Token      composer.ComposerToken
	Source     string
	cancel     context.CancelFunc
	generation int
}

func (m *completion) Close() {
	m.Open = false
	m.botsOnly = false
	m.generation++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

func (m *completion) visible(app *App) bool {
	cur := app.C.Current()
	return m.Open && app.C.State().Draft() == m.Source && !cur.ReadOnly && !cur.Loading
}

// edit records an edit of the draft and opens the menu for the token at the
// caret: commands after a leading slash, files after an at sign.
func (m *completion) edit(app *App, value string) {
	m.editAt(app, value, composer.ComposerEditEnd(app.C.State().Draft(), value))
}

func (m *completion) editAt(app *App, value string, end int) {
	m.editToken(app, value, end, m.botsOnly)
}

func (m *completion) editToken(app *App, value string, end int, botsOnly bool) {
	defer app.Bump()
	c := app.C
	c.RememberDraft(value)
	app.Notice = ""
	app.closeMenus()
	m.Close()
	m.Token = composer.ComposerTokenAt(value, end)
	if m.Token.Kind == '/' && m.Input.Doc != nil && m.Input.Doc.Text().Len() > 0 && m.Input.Doc.Text().AttributesAt(0).Tag == conversation.ComposerCommandTag {
		// Undo or a caret at the chip's edge edits an already selected command.
		m.Token = composer.ComposerToken{}
	}
	m.Source = value
	m.selected = 0
	m.Choices = nil
	if m.Token.Kind == 0 {
		return
	}
	m.Open = true
	if m.Token.Kind == '/' {
		m.Choices = app.CommandChoices(m.Token.Query)
		m.state = app.commandMenuState()
		return
	}
	paired := c.CurrentAgentDevice().ID != ""
	if m.Token.Kind == '#' {
		if capability := c.CollaborationCapabilities(); paired || capability == nil || capability.Version < 1 {
			m.Close()
			return
		}
		m.Choices = composer.AgentChoices(m.Token.Query, c.AvailableAgents())
		return
	}
	m.state = tr("Searching project files…")
	// Agents to delegate to come first, then conversations of the workspace;
	// files follow as found.
	var refs []model.ComposerChoice
	if capability := c.CollaborationCapabilities(); !paired && capability != nil && capability.Version >= 1 {
		if _, ok := app.chatBot(); ok && capability.BotGroups {
			refs = composer.BotChoices(c.State().Bots(), c.State().Cwd, m.Token.Query)
			// The IM button explicitly targets assistants. A typed @ still
			// offers conversation references and files.
			if botsOnly {
				m.botsOnly = true
				m.Choices = refs
				m.state = fmt.Sprintf(tr("%d results"), 0)
				return
			}
		}
		refs = append(refs, composer.AgentChoices(m.Token.Query, c.AvailableAgents())...)
	}
	if !paired {
		refs = append(refs, app.ThreadChoices(m.Token.Query)...)
	}
	m.Choices = refs
	ctx, stop := context.WithTimeout(c.State().Ctx, 4*time.Second)
	m.cancel = stop
	version, root, query := m.generation, c.State().Cwd, m.Token.Query
	var host *svcclient.Client
	if c.RemoteHost() {
		host = c.State().Remote
	}
	go func() {
		defer stop()
		timer := time.NewTimer(120 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return
		}
		var files []string
		var err error
		if host == nil {
			files, err = projectfiles.IndexProjectFiles(ctx, root)
		} else {
			err = host.Call("host", svcproto.HostRequest{Action: "index", Project: root}, &files)
		}
		results := composer.FileChoices(files, query)
		c.Dispatch(func() {
			if m.generation != version || c.State().Cwd != root {
				return
			}
			defer app.Bump()
			if err != nil {
				m.state = tr("Unable to search files: ") + err.Error()
				return
			}
			m.Choices = append(append([]model.ComposerChoice(nil), refs...), results...)
			if m.selected >= len(m.Choices) {
				m.selected = 0
			}
			m.state = tr("No matching files")
		})
	}()
}

// choose applies a choice and returns the new draft.
func (m *completion) choose(app *App, index int) {
	c := app.C
	if !m.visible(app) || index < 0 || index >= len(m.Choices) {
		return
	}
	choice, token, value := m.Choices[index], m.Token, m.Source
	m.Close()
	if token.Kind == '#' {
		c.RememberDraft(composer.InsertAgentReference(value, token, choice.Agent, choice.Name))
		return
	}
	if token.Kind == '@' {
		if choice.BotID != "" {
			c.RememberDraft(composer.InsertBotMention(value, token, choice.Name))
			return
		}
		if choice.Agent != "" {
			c.RememberDraft(composer.InsertAgentReference(value, token, choice.Agent, choice.Name))
			return
		}
		if choice.Ref != nil {
			c.RememberDraft(composer.InsertThreadReference(value, token, *choice.Ref, choice.Name))
			c.PrefetchReference(*choice.Ref)
			return
		}
		c.RememberDraft(composer.InsertFileReference(value, token, choice.Name))
		return
	}
	if choice.Name == "mention" {
		m.edit(app, "@")
		return
	}
	if !agent.IsHostCommand(choice.Name) {
		// Stage executable commands; selecting a menu item is not submission.
		c.RememberDraft("/" + choice.Name + " ")
		return
	}
	c.RememberDraft("/" + choice.Name)
	app.send()
}

func (app *App) composerPlaceholder(inBot, tiled bool) string {
	cc := app.C
	cur := cc.Current()
	placeholder := tr("Message… / Commands · @ Files")
	if inBot {
		placeholder = tr("Message")
	} else if cur.Busy {
		placeholder = platformShortcutText(tr("Enter to queue, ⌘Enter to steer now"))
		if app.threadAwaitsUser(cur) {
			placeholder = tr("Enter to queue")
		}
	}
	if cc.CurrentAgentDevice().ID != "" {
		placeholder = tr("Message… @ Project files")
		if cur.Busy {
			placeholder = tr("Enter to queue")
		}
	}
	return placeholder
}

func (app *App) composerInput(inBot bool) {
	c := ui.Current()
	cc := app.C
	cur := cc.Current()
	m := &app.Complete
	m.Input.Commands = app.knownCommandChoices("")
	m.Input.OnKey = func(key ui.Key, mods ui.Modifiers) bool {
		// The editor's bold command otherwise owns the sidebar shortcut.
		if key == ui.KeyB && (mods == ui.Cmd || mods == ui.Cmd|ui.Alt) {
			for _, shortcut := range app.desktopShortcuts() {
				if shortcut.key == key && shortcut.mods == mods {
					shortcut.run()
					app.Bump()
					return true
				}
			}
		}
		switch key {
		case ui.KeyLeft, ui.KeyRight, ui.KeyHome, ui.KeyEnd:
			if m.Open {
				m.Close()
				app.Bump()
			}
		}
		return false
	}
	tiled := app.inTiledMode()
	minLines := 2
	if inBot || tiled {
		minLines = 1
	}
	label := tr("Message ") + cc.CurrentAgentControls().Name()
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
		width := min(app.ContentWidth(), max(200, c.Size().Peek().Width-340))
		owner := fmt.Sprintf("%s:%d:%s", cc.State().Cwd, cur.ID, cc.CurrentAgent())
		if owner != m.Input.Owner {
			m.Close()
		}
		fontSize := widgets.DesktopComposerFontSize(widgets.DesktopMessageFontSize())
		initialMount := true
		editorFocused := false
		shownPlaceholder := app.composerPlaceholder(inBot, tiled)
		editorBox := ui.Box().Style(s.Width(s.Fill), s.MinWidth(0))
		editorBox.Children(func() {
			ui.DynamicOn(func() string {
				app.track()
				next := app.composerPlaceholder(inBot, tiled)
				// Only swap the editor's placeholder while the draft is empty so
				// Busy changes never interrupt mid-typing IME composition.
				if strings.TrimSpace(cc.State().Draft()) == "" {
					shownPlaceholder = next
				}
				return shownPlaceholder
			}, func(placeholder string) {
			in := app.ThreadInput(&m.Input, cc.State().Draft(), owner, label, placeholder, fontSize, width, minLines, 10, func(text string) {
				_, caret := m.Input.Doc.Selection()
				end := len(conversation.InlineThreadRaw(m.Input.Doc.Text().Slice(0, caret)))
				m.editAt(app, text, end)
			}).
				Disabled(func() bool { thread := cc.Current(); return thread.ReadOnly || thread.Loading }).
				OnFocus(func(focused bool) { editorFocused = focused })
			if initialMount || editorFocused {
				in.AutoFocus()
			}
			initialMount = false
			if inBot || tiled {
				// Use ThreadInput's measured line height, including a single line,
				// so tiled panes match the inactive composer height without jumping.
				in.Style(s.MinHeight(0))
			}
			ui.Watch(cc.State().Draft, func(draft, _ string) {
				m.Input.Commands = app.knownCommandChoices("")
				m.Input.Sync(draft, nil)
			})
			ui.Watch(func() bool {
				app.revSignal().Get()
				thread := cc.Current()
				return app.focusComposer && !thread.ReadOnly && !thread.Loading
			}, func(requested, _ bool) {
				if requested {
					in.Focus()
					app.focusComposer = false
				}
			})
			if m.Input.Moved {
				m.Close()
			}
			in.OnShortcut(ui.Cmd, ui.KeyK, app.openConversationSwitcher)
			in.OnShortcut(0, ui.KeyEnter, func() {
				thread := cc.Current()
				if m.visible(app) {
					m.choose(app, m.selected)
				} else if !thread.Loading || thread.Busy {
					app.send()
				}
				m.Input.SetRaw(cc.State().Draft())
				app.Bump()
			})
			in.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
				thread := cc.Current()
				if !m.visible(app) && (!thread.Loading || thread.Busy) {
					app.SendDraft(thread.Busy)
					m.Input.SetRaw(cc.State().Draft())
					app.Bump()
				}
			})
			in.OnKey(func(event ui.KeyEvent) bool {
				if event.Mods != 0 {
					return false
				}
				if m.visible(app) {
					switch event.Key {
					case ui.KeyUp, ui.KeyDown:
						if n := len(m.Choices); n > 0 {
							step := 1
							if event.Key == ui.KeyUp {
								step = -1
							}
							m.selected = (m.selected + step + n) % n
							app.Bump()
						}
						return true
					case ui.KeyTab:
						m.choose(app, m.selected)
						m.Input.SetRaw(cc.State().Draft())
						app.Bump()
						return true
					case ui.KeyEscape:
						m.Close()
						app.Bump()
						return true
					}
				}
				if event.Key != ui.KeyUp && event.Key != ui.KeyDown {
					return false
				}
				draft := cc.State().Draft()
				thread := cc.Current()
				if len(cc.State().Attachments()) > 0 || (draft != "" && !app.recall.showing(thread.ID, draft)) {
					return false
				}
				delta := 1
				if event.Key == ui.KeyDown {
					delta = -1
				}
				if text, ok := app.recall.step(thread.ID, draft, sentPrompts(thread, msgfmt.MessageDraft), delta); ok && text != draft {
					cc.RememberDraft(text)
					m.Input.SetRaw(text)
					return true
				}
				return false
			})
			in.OnClick(func() {
				defer app.Bump()
				m.Close()
			})
			})
		})
		hint := func() string {
			app.track()
			return m.Input.CommandHint()
		}
		ui.Show(func() bool { return hint() != "" }, func() {
			ui.Text(hint).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.Width(s.Fill))
		})
		open := app.boundBool(func() bool { return m.visible(app) }, func(value bool) {
			if !value {
				m.Close()
			}
		})
		ui.PopoverBase(editorBox, open, func(panel ui.Element) {
			panel.Style(s.Width(440), s.Padding(8), s.Gap(4), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(12), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}), widgets.PopoverMotion)
			ui.DynamicOn(app.revSignal().Get, func(_ uint64) {
				title := tr("Commands")
				if m.Token.Kind == '#' {
					title = tr("Agents")
				}
				if m.Token.Kind == '@' {
					title = tr("Project files")
					for _, choice := range m.Choices {
						if choice.Agent != "" {
							title = tr("Agents, conversations and project files")
							break
						}
						if choice.Ref != nil {
							title = tr("Conversations and project files")
						}
					}
				}
				if m.botsOnly {
					title = tr("Mention assistant")
				}
				ui.Text(title).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Faint), s.Padding(4, 8, 2, 8))
				if len(m.Choices) == 0 {
					ui.Text(tr(m.state)).Style(s.FontSize(12), s.TextColor(widgets.Muted), s.Padding(8))
				} else {
					const maxVisible = 7
					start := 0
					if m.selected >= maxVisible {
						start = m.selected - maxVisible + 1
					}
					end := min(start+maxVisible, len(m.Choices))
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						for i := start; i < end; i++ {
							item := m.Choices[i]
							text, detail := "/"+item.Name, item.Detail
							if m.Token.Kind == '#' {
								text = "#" + item.Name
							}
							if m.Token.Kind == '@' {
								text, detail = item.Name, ""
								if item.BotID != "" || item.Agent != "" {
									text = "@" + item.Name
								}
								if item.Ref != nil || item.BotID != "" || item.Agent != "" {
									detail = item.Detail
								}
							}
							key := item.Name
							if item.BotID != "" {
								key = "bot:" + item.BotID
							} else if item.Agent != "" {
								key = item.Agent
							} else if item.Ref != nil {
								key = item.Ref.URL()
							}
							selected := i == m.selected
							row := widgets.Quiet().Key("choice:" + key).Style(s.Width(s.Fill)).Style(s.Direction(s.Horizontal)).Style(s.Align(s.Center)).Style(s.Height(0)).Style(s.MinHeight(38)).Style(s.Padding(6, 8)).Style(s.Gap(10)).Label(text).Style(widgets.HoverColors)
							if selected {
								row.Style(s.Background(widgets.SelectedBg))
							}
							row.Children(func() {
								switch {
								case item.BotID != "":
									widgets.BotAvatarBySpec(item.Avatar, item.Name, item.Name, false, false, 24, widgets.Chosen, widgets.Ink)
								case item.Agent != "":
									widgets.AgentIcon(item.Agent, 16)
								case item.Ref != nil:
									widgets.Icon("message-circle", 15, widgets.Muted)
								case m.Token.Kind == '@':
									widgets.Icon("file", 15, widgets.Muted)
								default:
									widgets.Icon("terminal-2", 15, widgets.Muted)
								}
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
									ui.Text(text).Style(s.FontSize(13), s.FontWeight(s.Weight(map[bool]int{true: 500, false: 400}[selected])), s.SingleLine(true), s.Ellipsis("…"))
									if detail != "" {
										ui.Text(detail).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
									}
								})
							})
							row.OnClick(func() {
								defer app.Bump()
								m.choose(app, i)
								app.focusComposer = true
							})
						}
					})
				}
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(2, 4), s.Background(widgets.Line))
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(3, 8, 2, 8)).Children(func() {
					ui.Text(tr("↑ ↓ select · Enter / Tab confirm · Esc close")).Style(s.FontSize(10), s.TextColor(widgets.Faint))
					ui.Spacer()
					if !m.botsOnly || len(m.Choices) > 1 {
						ui.Textf(tr("%d results"), len(m.Choices)).Style(s.FontSize(10), s.TextColor(widgets.Faint), s.FontFeatures("tnum"))
					}
				})
			})
		}, ui.Placement{Side: ui.SideTop, Offset: 20, Align: s.Start})
	})
}

// composerContextMeter displays observed token / context window usage right
// beside the send button, with a popover breakdown and one-click fresh-thread
// continuation when a conversation grows large.
func (app *App) composerContextMeter(cur model.Thread) {
	u := cur.Usage
	if cur.ID == 0 || u == nil || (u.Last.TotalTokens <= 0 && u.Total.TotalTokens <= 0) {
		return
	}
	hasWindow := u.ModelContextWindow != nil && *u.ModelContextWindow > 0
	var pct float64
	label := usageTokenCount(u.Total.TotalTokens)
	if hasWindow {
		pct = math.Min(100, 100*float64(u.Last.TotalTokens)/float64(*u.ModelContextWindow))
		label = fmt.Sprintf("%.0f%%", pct)
	}
	tint := widgets.Muted
	dotColor := widgets.Faint
	switch {
	case hasWindow && pct >= 88:
		tint = widgets.Danger
		dotColor = widgets.Danger
	case hasWindow && pct >= 70:
		tint = widgets.WarnInk
		dotColor = widgets.WarnInk
	case hasWindow:
		dotColor = widgets.Success
	}
	open := ui.NewSignal(false)
	tip := UsageSummary(u)
	btn := widgets.Quiet().Key("context-meter").Label(tip).Tooltip(tip).Style(
		s.Height(26), s.Padding(0, 7), s.Gap(5), s.Radius(7), s.NoShrink(true), widgets.HoverColors,
	)
	btn.Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotColor), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(tint), widgets.TabularNums, s.SingleLine(true))
	})
	btn.OnClick(func() { open.Set(!open.Peek()) })
	ui.PopoverBase(btn, open, func(panel ui.Element) {
		panel.Style(
			s.Width(270), s.Padding(14), s.Gap(10),
			s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border),
			s.Radius(12), s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: widgets.Shadow}), widgets.PopoverMotion,
		)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Text(tr("Context window")).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(widgets.Ink), s.Grow(1))
			ui.Text(label).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(tint), widgets.TabularNums)
		})
		if hasWindow {
			barColor := widgets.Accent
			if pct >= 88 {
				barColor = widgets.Danger
			} else if pct >= 70 {
				barColor = widgets.WarnInk
			}
			ui.Box().Style(s.Width(s.Fill), s.Height(5), s.Radius(2.5), s.Background(widgets.Subtle), s.Overflow(s.Clip)).Children(func() {
				ui.Box().Style(s.Width(s.Percent(float32(pct))), s.Height(5), s.Radius(2.5), s.Background(barColor))
			})
			ui.Textf(tr("%s / %s tokens in latest turn"), usageTokenCount(u.Last.TotalTokens), usageTokenCount(*u.ModelContextWindow)).
				Style(s.FontSize(11), s.TextColor(widgets.Muted), widgets.TabularNums)
		}
		if u.Last.CachedInputTokens != nil && *u.Last.CachedInputTokens > 0 {
			ui.Textf(tr("Cached input: %s"), usageTokenCount(*u.Last.CachedInputTokens)).
				Style(s.FontSize(11), s.TextColor(widgets.Muted), widgets.TabularNums)
		}
		if u.Total.TotalTokens > 0 {
			ui.Textf(tr("Session total: %s tokens"), usageTokenCount(u.Total.TotalTokens)).
				Style(s.FontSize(11), s.TextColor(widgets.Muted), widgets.TabularNums)
		}
		if hasWindow && pct >= 70 {
			ui.Text(tr("Context is getting full. Start a fresh conversation with a reference to keep responses fast and focused.")).
				Style(s.FontSize(11), s.TextColor(widgets.Muted), s.LineHeight(1.4))
		}
		if app.C.ThreadRef(cur).Valid() {
			cont := widgets.Quiet().Key("continue-fresh-thread").Label(tr("Continue in fresh thread")).Style(
				s.Width(s.Fill), s.Height(30), s.Padding(0, 10), s.Gap(6), s.Radius(8),
				s.Background(widgets.Subtle), s.BorderWidth(1), s.BorderColor(widgets.Line),
				s.Justify(s.Center), widgets.HoverColors,
			)
			cont.Children(func() {
				widgets.Icon("arrow-up-right", 14, widgets.LinkInk)
				ui.Text(tr("Continue in fresh thread")).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink), s.SingleLine(true))
			})
			cont.OnClick(func() {
				open.Set(false)
				app.ContinueInFreshThread()
			})
		}
	}, ui.Placement{Side: ui.SideTop, Offset: 8, Align: s.End})
}

// picker is a composer control that opens a panel of choices above it.
func (app *App) picker(open *bool, width float32, trigger func(), panel func()) {
	opened := app.boundBool(func() bool { return *open }, func(value bool) { *open = value })
	b := widgets.Quiet().Style(s.PaddingX(4))
	if app.inTiledMode() {
		b.Style(s.Height(24), s.PaddingX(4), s.MinWidth(0), s.Shrink(1), s.Overflow(s.Clip))
	}
	b.Children(trigger)
	b.OnClick(func() {
		defer app.Bump()
		app.profileOpen = false
		opened.Set(!opened.Peek())
	})
	ui.PopoverBase(b, opened, func(p ui.Element) {
		p.Style(s.Width(width), s.Padding(14), s.Gap(10), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(12), s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: widgets.Shadow}), widgets.PopoverMotion)
		panel()
	}, ui.Placement{Side: ui.SideTop, Offset: 8, Align: s.Start})
}

func (app *App) choiceList(items []string, selected string, label func(string) string, pick func(string)) {

	ui.Column().Style(s.Gap(3)).Children(func() {
		for _, v := range items {
			b := widgets.Quiet().Key(v).Style(s.Width(s.Fill))
			if v == selected {
				b.Style(s.Background(widgets.Chosen))
			}
			b.Children(func() { ui.Text(label(v)) })
			b.OnClick(func() {
				defer app.Bump()
				pick(v)
			})
		}
	})
}

func (app *App) modelPicker() {
	cc := app.C
	tiled := app.inTiledMode()
	app.picker(&app.modelOpen, 280, func() {
		fontSize := float32(12)
		if tiled {
			fontSize = widgets.TypeCaption
		}
		ui.Text(func() string {
			app.track()
			b := cc.CurrentAgentControls()
			return b.ModelLabel(b.Model())
		}).Style(s.FontSize(fontSize), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		if !tiled {
			widgets.Icon("chevron-down", 12, widgets.Faint)
		}
	}, app.modelMenu)
}

func (app *App) effortPicker() {
	cc := app.C
	b := cc.CurrentAgentControls()
	tiled := app.inTiledMode()
	app.picker(&app.effortOpen, 220, func() {
		fontSize := float32(12)
		if tiled {
			fontSize = widgets.TypeCaption
		}
		ui.Text(func() string {
			app.track()
			return tr(textutil.FirstNonEmpty(b.Effort(), "Default effort"))
		}).Style(s.TextColor(widgets.Muted), s.FontSize(fontSize), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		if !tiled {
			widgets.Icon("chevron-down", 12, widgets.Faint)
		}
	}, func() {
		ui.Text(tr("Thinking")).Style(s.FontWeight(600))
		app.choiceList(b.EffortChoices(), b.Effort(), func(v string) string { return tr(textutil.FirstNonEmpty(v, "Default")) }, func(v string) { b.SetEffort(v); app.effortOpen = false })
	})
}

func (app *App) agentPicker() {

	opened := app.boundBool(func() bool { return app.agentOpen }, func(value bool) { app.agentOpen = value })
	cc := app.C
	tiled := app.inTiledMode()
	agent := cc.CurrentAgent()
	name := model.AgentName(agent)

	locked := func() bool {
		cur := cc.Current()
		return cur.ID != 0 && (cur.Busy || cur.Loading || cur.ReadOnly)
	}
	b := widgets.Quiet().Style(s.PaddingX(4)).Disabled(locked).Label(name).Tooltip(name)
	if tiled {
		b.Style(s.Width(24), s.Height(24), s.Padding(0), s.Justify(s.Center), s.NoShrink(true))
	}
	b.Children(func() {
		if tiled {
			widgets.AgentIcon(agent, 14)
			return
		}
		widgets.AgentIcon(agent, 18)
		ui.Text(name)
		ui.Show(func() bool {
			app.track()
			return cc.AgentSpeedBadge(agent) != ""
		}, func() {
			ui.Text(func() string {
				app.track()
				return cc.AgentSpeedBadge(agent)
			}).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(widgets.Muted))
		})
		ui.Show(func() bool { return !locked() }, func() {
			widgets.Icon("chevron-down", 12, widgets.Muted)
		})
	})
	b.OnClick(func() {
		defer app.Bump()
		if locked() {
			return
		}
		app.profileOpen = false
		opened.Set(!opened.Peek())
	})
	ui.PopoverBase(b, opened, func(p ui.Element) {
		p.Style(s.Width(200), s.Padding(5), s.Gap(1), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(12), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}), widgets.PopoverMotion)
		ui.Text(tr("Agents")).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Muted), s.Padding(5, 9, 5, 9))
		ui.For(func() []string {
			app.track()
			return cc.AvailableAgents()
		}, func(id string) string { return id }, func(id string) {
			selected := id == agent
			item := widgets.Quiet().Key(id).Style(s.Width(s.Fill)).Style(s.Height(34)).Style(s.Gap(10))
			if selected {
				item.Style(s.Background(widgets.SelectedBg))
			}
			item.Children(func() {
				widgets.AgentIcon(id, 16)
				ui.Text(model.AgentName(id)).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0))
				ui.Show(func() bool {
					app.track()
					return cc.AgentSpeedBadge(id) != ""
				}, func() {
					ui.Text(func() string {
						app.track()
						return cc.AgentSpeedBadge(id)
					}).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(widgets.Muted))
				})
				if selected {
					ui.Text("✓").Style(s.FontSize(13), s.TextColor(widgets.Muted))
				}
			})
			item.OnClick(func() {
				defer app.Bump()
				app.agentOpen = false
				app.profileOpen = false
				opened.Set(false)
				cc.SelectThreadAgent(id)
			})
		})
	}, ui.Placement{Side: ui.SideTop, Offset: 8, Align: s.Start})
}

func (app *App) profilePicker() {
	cc := app.C
	cur := cc.Current()
	agent := cc.CurrentAgent()
	views := cc.ProfileViews()
	if len(views) == 0 {
		return
	}
	var usable []profile.View
	var active profile.View
	var hasActive bool
	curPID := cc.CurrentProfileID()
	for _, v := range views {
		if v.ID == curPID {
			active = v
			hasActive = true
		}
		if v.Agent == agent && !v.Archived && v.Enabled && v.Usable {
			usable = append(usable, v)
		}
	}
	// Keep the single legacy profile composer uncluttered; show the picker
	// whenever the agent has multiple usable profiles, a non-legacy profile
	// is active, or an existing thread is bound to a non-legacy profile.
	show := len(usable) > 1 ||
		(hasActive && !active.Legacy) ||
		(cur.ID != 0 && curPID != "" && curPID != profile.LegacyID(agent))
	if !show {
		return
	}

	label := curPID
	if hasActive {
		label = textutil.FirstNonEmpty(active.Name, active.ID)
	}
	if label == "" {
		label = tr("Default")
	}

	locked := func() bool {
		c := cc.Current()
		return c.ID != 0 && (c.Busy || c.Loading || c.ReadOnly)
	}
	opened := app.boundBool(func() bool { return app.profileOpen }, func(value bool) { app.profileOpen = value })
	b := widgets.Quiet().Key("profile-picker").Style(s.PaddingX(6)).Disabled(locked).Label(label).Tooltip(tr("Switch profile for new conversation"))
	b.Children(func() {
		unhealthy := !hasActive || active.Archived || !active.Enabled || !active.Usable
		color := widgets.Muted
		if unhealthy {
			color = widgets.Danger
		}
		ui.Text(label).Style(s.FontSize(12), s.TextColor(color), s.SingleLine(true))
		ui.Show(func() bool { return !locked() }, func() {
			widgets.Icon("chevron-down", 12, widgets.Faint)
		})
	})
	b.OnClick(func() {
		defer app.Bump()
		if locked() {
			return
		}
		app.agentOpen = false
		app.modelOpen, app.effortOpen, app.permissionsOpen = false, false, false
		opened.Set(!opened.Peek())
	})
	ui.PopoverBase(b, opened, func(p ui.Element) {
		p.Style(s.Width(240), s.Padding(5), s.Gap(1), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(12), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}), widgets.PopoverMotion)
		ui.Text(tr("Profiles")).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Muted), s.Padding(5, 9, 5, 9))
		for _, v := range usable {
			selected := v.ID == curPID
			item := widgets.Quiet().Key("profile:" + v.ID).Style(s.Width(s.Fill)).Style(s.Height(36)).Style(s.Gap(8))
			if selected {
				item.Style(s.Background(widgets.SelectedBg))
			}
			item.Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(textutil.FirstNonEmpty(v.Name, v.ID)).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"))
					if sub := profileAuthSummary(v); sub != "" {
						ui.Text(sub).Style(s.FontSize(10), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
					}
				})
				if selected {
					ui.Text("✓").Style(s.FontSize(13), s.TextColor(widgets.Muted))
				}
			})
			item.OnClick(func() {
				defer app.Bump()
				app.profileOpen = false
				opened.Set(false)
				cc.SelectThreadProfile(v.ID)
			})
		}
	}, ui.Placement{Side: ui.SideTop, Offset: 8, Align: s.Start})
}

func (app *App) permissionsPicker() {

	opened := app.boundBool(func() bool { return app.permissionsOpen }, func(value bool) { app.permissionsOpen = value })
	cc := app.C

	selected := cc.CurrentPermissionPolicy()
	choice := permissionChoiceFor(selected)
	tiled := app.inTiledMode()
	btnSize, iconSize := float32(32), float32(15)
	if tiled {
		btnSize, iconSize = 24, 13
	}
	b := widgets.Quiet().Style(s.Width(btnSize), s.Height(btnSize), s.Justify(s.Center), s.PaddingX(0), s.NoShrink(true)).Label(choice.title).Tooltip(choice.title).Style(widgets.HoverColors)
	b.Children(func() {
		widgets.Icon(choice.icon, iconSize, choice.color)
	})
	b.OnClick(func() {
		defer app.Bump()
		opened.Set(!opened.Peek())
		app.modelOpen, app.effortOpen, app.profileOpen = false, false, false
	})
	ui.PopoverBase(b, opened, func(p ui.Element) {
		p.Style(s.Width(390), s.Padding(16), s.Gap(10), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(12), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}), widgets.PopoverMotion)
		title := cc.CurrentAgentControls().Name() + tr(" permissions")
		ui.Text(title).Style(s.FontWeight(600))
		permissionOptions(selected, func(v string) {
			cc.SetCurrentPermissionPolicy(v)
			opened.Set(false)
		})
	}, ui.Placement{Side: ui.SideTop, Offset: 10, Align: s.End})
}

type permissionChoice struct {
	value, title, detail, icon string
	color                      s.Color
}

func permissionChoices() []permissionChoice {
	return []permissionChoice{
		{value: "on-request", title: tr("Ask when needed"), detail: tr("Always ask before editing external files or accessing the internet"), icon: "hand-stop", color: widgets.Muted},
		{value: "on-failure", title: tr("Automatic approval"), detail: tr("Request approval only for detected risky actions"), icon: "shield-check", color: widgets.Muted},
		{value: "never", title: tr("Full access"), detail: tr("Unrestricted access to the internet and any file on your computer"), icon: "shield-exclamation", color: widgets.RiskInk},
	}
}

func (app *App) threadAwaitsUser(t model.Thread) bool {
	if t.ID == 0 {
		return false
	}
	for _, a := range app.C.State().Approvals() {
		if !a.BlocksTurn() {
			continue
		}
		if at, ok := appmodel.MatchApprovalThread(app.C.AllThreads(), a); ok && at.ID == t.ID {
			return true
		}
	}
	return false
}

func permissionChoiceFor(policy string) permissionChoice {
	for _, choice := range permissionChoices() {
		if choice.value == policy {
			return choice
		}
	}
	return permissionChoices()[0]
}

func permissionChoiceTitle(policy string) string { return permissionChoiceFor(policy).title }

func permissionOptions(selected string, pick func(string)) {

	ui.Column().Style(s.Gap(3)).Children(func() {
		for _, choice := range permissionChoices() {
			b := widgets.Quiet().Key(choice.value).Style(s.Width(s.Fill)).Style(s.Height(0)).Style(s.MinHeight(52)).Style(s.Padding(8)).Style(s.Gap(10))
			if choice.value == selected {
				b.Style(s.Background(widgets.SelectedBg))
			}
			b.Children(func() {
				widgets.Icon(choice.icon, 22, choice.color)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(choice.title).Style(s.FontWeight(600), s.TextColor(choice.color), s.FontSize(13))
					ui.Text(choice.detail).Style(s.FontSize(11), s.TextColor(choice.color))
				})
				if choice.value == selected {
					ui.Text("✓").Style(s.FontSize(18), s.TextColor(widgets.Muted))
				}
			})
			b.OnClick(func() {
				pick(choice.value)
			})
		}
	})
}
