package desktopui

import (
	"context"
	"fmt"
	"mime"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/agent"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	conversation "miya/internal/chat/view"
	projectfiles "miya/internal/project/files"
	svcclient "miya/internal/service/client"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

func (app *App) composerArea() {

	cc := app.C
	cur := cc.Current()
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
		// TODO(mygo 1.0): .MaxWidth(app.ContentWidth() + 56) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(app.ContentWidth()+56), s.Padding(0, 28, 10, 28), s.Gap(10)).Children(func() {
			// What shows above the composer comes and goes in place: the
			// ideas, the requests, the queue. Each is keyed, so that one
			// leaving does not make another look new.
			_, inBotWorkspace := cc.BotForPath(cc.State().Cwd)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if cur.ID == 0 && !inBotWorkspace {
				st := app.currentRepoStatus(app.repoRootFor(cur), false)
				// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
				ui.Column().Key("suggestions").Style(s.Width(s.Fill), s.Gap(8)).Style(widgets.Reveal).Children(func() {
					ui.Text(tr("A few ideas to get started")).Style(s.AlignSelf(s.Start), s.FontSize(11), s.TextColor(widgets.Faint), s.Padding(0, 2, 0, 2))
					ui.Row().Style(s.Gap(10)).Children(func() {
						if st.IsRepo && st.TotalChanges() > 0 {
							// TODO(mygo 1.0): suggestion no longer takes a context: give the key to the element it makes with .Key
							app.suggestion("file-diff", tr("Review uncommitted changes"), tr("Review my uncommitted changes for bugs, edge cases, and regressions."))
							// TODO(mygo 1.0): suggestion no longer takes a context: give the key to the element it makes with .Key
							app.suggestion("git-commit", tr("Draft a commit message"), tr("Inspect my current git changes and draft a concise commit message."))
							// TODO(mygo 1.0): suggestion no longer takes a context: give the key to the element it makes with .Key
							app.suggestion("bug", tr("Find and fix a bug in my code"), tr("Find and fix a bug in my code. Explain the root cause and verify the fix."))
						} else {
							// TODO(mygo 1.0): suggestion no longer takes a context: give the key to the element it makes with .Key
							app.suggestion("code", tr("Explain this codebase"), tr("Give me a concise architectural overview of this project and its key files."))
							// TODO(mygo 1.0): suggestion no longer takes a context: give the key to the element it makes with .Key
							app.suggestion("bug", tr("Find and fix a bug in my code"), tr("Find and fix a bug in my code. Explain the root cause and verify the fix."))
							// TODO(mygo 1.0): suggestion no longer takes a context: give the key to the element it makes with .Key
							app.suggestion("file-text", tr("Write tests for recent changes"), tr("Inspect recent changes in this project and write focused tests covering key edge cases."))
						}
					})
				})
			}
			ui.Dynamic(func() {
				app.track()
				cur := cc.Current()
				msg, reconnect := cc.CurrentAgentControls().Problem()
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if msg != "" || len(cc.State().Approvals()) > 0 {
					ui.Column().Key("requests").Style(s.Width(s.Fill), s.Gap(8)).Style(widgets.Reveal).Children(func() {
						if msg != "" {
							ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
								widgets.MutedText(msg).Style(s.Grow(1)).Style(s.MinWidth(0))
								// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
								widgets.Quiet().Key("reconnect").Children(func() { ui.Text(tr("Reconnect")) }).OnClick(func() {
									defer app.Bump()
									if reconnect {
										cc.CurrentAgentControls().Reconnect()
									}
								})
							})
						}
						for _, a := range cc.State().Approvals() {
							// TODO(mygo 1.0): approvalView no longer takes a context: give the key to the element it makes with .Key
							app.approvalView(a)
						}
					})
				}
				app.queueView(cur)
				app.taskStatus(cur)
				app.collaborationTasks(cur)
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
			}, app.composerBox)
		})
	})
}

func (app *App) suggestion(symbol, text, prompt string) {
	b := widgets.Quiet().Style(s.Direction(s.Vertical)).Style(s.Align(s.Start)).Style(s.Justify(s.SpaceBetween)).Style(s.Grow(1)).Style(s.Basis(0)).Style(s.MinWidth(0)).Style(s.Height(84)).Style(s.Padding(13, 14)).
		Style(s.Background(widgets.Subtle)).Style(s.BorderWidth(1), s.BorderColor(widgets.Line)).Style(s.Radius(12))
	b.Style(s.Hover(s.Background(widgets.Hover), s.BorderColor(widgets.Border)), s.Pressed(s.Background(widgets.Pressed), s.BorderColor(widgets.Border)))
	b.Style(widgets.HoverColors)
	b.Children(func() {
		widgets.Icon(symbol, 17, widgets.Muted)
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(widgets.Ink), s.MaxLines(2), s.LineHeight(1.35))
	})
	b.OnClick(func() {
		defer app.Bump()
		app.C.RememberDraft(prompt)
		app.focusComposer = true
	})
}

func (app *App) composerBox() {

	cc := app.C
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	box := ui.Column().Style(s.Background(widgets.Panel), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(16), s.Padding(12, 14, 10, 14), s.Gap(8), s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: s.RGBA(0, 0, 0, 0.04)})).Style(widgets.HoverColors)

	// TODO(mygo 1.0): FileDragOver() is gone: use .OnFileDragOver(func(over bool) { … })
	over := ui.NewSignal(false)
	shadow := s.RGBA(0, 0, 0, 0.07)
	if app.Dark {
		shadow = s.RGBA(0, 0, 0, 0.32)
	}
	box.Style(
		s.FocusWithin(s.BorderColor(widgets.Border.Mix(widgets.Ink, 0.18)), s.Shadow(s.BoxShadow{Y: 3, Blur: 12, Color: shadow})),
		s.When(over, s.BorderColor(widgets.Accent), s.Background(widgets.Subtle), s.Shadow(s.BoxShadow{Y: 2, Blur: 10, Color: widgets.FocusShadow})))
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Dynamic(func() {
			if paths := cc.State().Attachments(); len(paths) > 0 {
				ui.Row().Key("attachments").Style(s.Wrap(true), s.Gap(8), s.Width(s.Fill), s.MinWidth(0)).Style(widgets.Reveal).Children(func() {
					for _, p := range paths {
						// TODO(mygo 1.0): attachmentPreview no longer takes a context: give the key to the element it makes with .Key
						app.attachmentPreview(p)
					}
				})
			}
		})
		app.composerInput()
		ui.Row().Style(s.Align(s.Center), s.Gap(2)).Children(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			widgets.ToolButton("plus", tr("Add context")).Key("attach").OnClick(func() {
				defer app.Bump()
				app.attachFiles()
			})
			app.agentPicker()
			ui.Spacer()
			app.permissionsPicker()
			caps := cc.CurrentAgentControls().Caps()
			if caps.Models {
				app.modelPicker()
			}
			if caps.Effort {
				app.effortPicker()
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
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if cur.Busy && hasDraft {
					q := widgets.Quiet().Key("steer-draft").Label(tr("Steer now")).Tooltip(tr("Insert message into the current turn · ⌘Enter"))
					q.Children(func() {
						widgets.Icon("arrow-up", 14, widgets.Muted)
						ui.Text(tr("Steer now"))
					})
					q.OnClick(func() {
						defer app.Bump()
						app.SendDraft(true)
					})
				}
				send := ui.ButtonBase().Key("send").Style(s.Width(30), s.Height(30), s.Radius(15), s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(label).Tooltip(label).Disabled(disabled)
				if disabled {
					// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					send.Style(s.Background(widgets.Chosen)).Style(ui.LiveOpacity(0.5))
				} else {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					send.Style(s.Background(widgets.Ink))
					// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					send.Style(s.Hover(s.Background(widgets.SendHover)), s.Pressed(s.Background(widgets.SendHover)))
				}
				send.Style(widgets.HoverColors)
				send.Children(func() {
					fg := widgets.Canvas
					if disabled {
						fg = widgets.Muted
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if stopping {
						ui.Box().Style(s.Width(10), s.Height(10), s.Radius(2.5), s.Background(fg))
					} else {
						widgets.Icon(symbol, 16, fg)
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

func (app *App) attachmentPreview(path string) {

	remove := func() { app.C.RemoveAttachment(path) }
	name := filepath.Base(path)
	if strings.HasPrefix(mime.TypeByExtension(filepath.Ext(path)), "image/") {
		// The caller keys each by its path: one added comes in, one
		// removed fades where it stood.
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Box().Style(s.Width(160), s.Height(120), s.NoShrink(true)).Style(widgets.Reveal).Children(func() {
			var img ui.ImageSource
			if strings.HasPrefix(path, "miya-server:") {
				img = app.remoteMessageImage(serverAttachmentSource(path))
			} else {
				img = widgets.CachedImage(path)
			}
			if img != nil {
				ui.Image(func() ui.ImageSource { return img }).Fit(ui.Cover).Style(s.Width(160), s.Height(120), s.Radius(8))
			} else {
				ui.Box().Style(s.Width(160), s.Height(120), s.Radius(8), s.Background(widgets.Bubble))
			}
			x := ui.ButtonBase().Key("remove").Style(s.Position(s.Absolute), s.Top(-3), s.Right(-3), s.Width(20), s.Height(20), s.Radius(10), s.Justify(s.Center), s.Align(s.Center), s.Background(s.Hex("#303030")), s.BorderWidth(2), s.BorderColor(widgets.Canvas)).Label(tr("Remove attachment ") + name).Tooltip(tr("Remove attachment"))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			x.Style(s.Hover(s.Background(s.Hex("#505050"))))
			x.Style(widgets.HoverColors)
			x.Children(func() { widgets.Icon("x", 12, widgets.Canvas) })
			x.OnClick(remove)
		})
		return
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(4), s.MinWidth(0), s.Padding(4), s.BorderWidth(1), s.BorderColor(widgets.Line), s.Radius(8)).Style(widgets.Reveal).Children(func() {
		ui.Text(name).Style(s.MaxWidth(200), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(widgets.Muted), s.FontSize(11))
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		x := widgets.Quiet().Key("remove").Style(s.Width(24), s.Height(24)).Style(s.PaddingX(3)).Style(s.Justify(s.Center)).Label(tr("Remove attachment ") + name).Tooltip(tr("Remove attachment"))
		x.Children(func() { widgets.Icon("x", 14, widgets.Muted) })
		x.OnClick(remove)
	})
}

// completion is the composer's menu of slash commands and project files.
type completion struct {
	Input      conversation.InlineThreadInput
	Open       bool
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
	if m.Token.Kind == '#' {
		if capability := c.CollaborationCapabilities(); capability == nil || capability.Version < 1 {
			m.Close()
			return
		}
		m.Choices = composer.AgentChoices(m.Token.Query, c.EnabledAgents())
		return
	}
	m.state = tr("Searching project files…")
	// Agents to delegate to come first, then conversations of the workspace;
	// files follow as found.
	var refs []model.ComposerChoice
	if capability := c.CollaborationCapabilities(); capability != nil && capability.Version >= 1 {
		refs = composer.AgentChoices(m.Token.Query, c.EnabledAgents())
	}
	refs = append(refs, app.ThreadChoices(m.Token.Query)...)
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
			if err != nil {
				m.state = tr("Unable to search files: ") + err.Error()
				return
			}
			m.Choices = append(append([]model.ComposerChoice(nil), refs...), results...)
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

func (app *App) composerInput() {
	c := ui.Current()
	cc := app.C
	cur := cc.Current()
	m := &app.Complete
	m.Input.Commands = app.knownCommandChoices("")
	placeholder := tr("Message… / Commands · @ Files")
	if cur.Busy {
		placeholder = tr("Enter to queue, ⌘Enter to steer now")
	}
	label := tr("Message ") + cc.CurrentAgentControls().Name()
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(4)).Children(func() {
		width := min(float32(744), max(200, c.Size().Get().Width-340))
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		in := app.ThreadInput(&m.Input, cc.State().Draft(), fmt.Sprintf("%s:%d:%s", cc.State().Cwd, cur.ID, cc.CurrentAgent()), label, placeholder, 13, width, 2, 10, func(text string) {
			_, caret := m.Input.Doc.Selection()
			end := len(conversation.InlineThreadRaw(m.Input.Doc.Text().Slice(0, caret)))
			m.editAt(app, text, end)
		}).
			Disabled(func() bool { thread := cc.Current(); return thread.ReadOnly || thread.Loading }).AutoFocus()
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
			if text, ok := app.recall.step(thread.ID, draft, sentPrompts(thread, app.draftOf), delta); ok && text != draft {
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
		// TODO(mygo 1.0): ui.PopoverBase takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
		ui.PopoverBase(in, open, func(panel ui.Element) {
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
				ui.Text(title).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Faint), s.Padding(4, 8, 2, 8))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
								if item.Agent != "" {
									text = "@" + item.Name
								}
								if item.Ref != nil || item.Agent != "" {
									detail = item.Detail
								}
							}
							key := item.Name
							if item.Agent != "" {
								key = item.Agent
							}
							if item.Ref != nil {
								key = item.Ref.URL()
							}
							selected := i == m.selected
							row := widgets.Quiet().Key("choice:" + key).Style(s.Width(s.Fill)).Style(s.Direction(s.Horizontal)).Style(s.Align(s.Center)).Style(s.Height(0)).Style(s.MinHeight(38)).Style(s.Padding(6, 8)).Style(s.Gap(10)).Label(text).Style(widgets.HoverColors)
							if selected {
								row.Style(s.Background(widgets.SelectedBg))
							}
							row.Children(func() {
								switch {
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
									// TODO(mygo 1.0): .FontWeight(map[bool]int{true: 500, false: 400}[selected]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontWeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(text).Style(s.FontSize(13), s.FontWeight(s.Weight(map[bool]int{true: 500, false: 400}[selected])), s.SingleLine(true), s.Ellipsis("…"))
									if detail != "" {
										ui.Text(detail).Style(s.FontSize(11), s.TextColor(widgets.Muted), s.SingleLine(true), s.Ellipsis("…"))
									}
								})
							})
							row.OnClick(func() {
								defer app.Bump()
								m.choose(app, i)
							})
						}
					})
				}
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(2, 4), s.Background(widgets.Line))
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(3, 8, 2, 8)).Children(func() {
					ui.Text(tr("↑ ↓ select · Enter / Tab confirm · Esc close")).Style(s.FontSize(10), s.TextColor(widgets.Faint))
					ui.Spacer()
					ui.Textf(tr("%d results"), len(m.Choices)).Style(s.FontSize(10), s.TextColor(widgets.Faint), s.FontFeatures("tnum"))
				})
			})
		}, ui.Placement{Side: ui.SideTop, Offset: 20, Align: s.Start})
	})
}

// picker is a composer control that opens a panel of choices above it.
func (app *App) picker(open *bool, width float32, trigger func(), panel func()) {
	opened := app.boundBool(func() bool { return *open }, func(value bool) { *open = value })
	b := widgets.Quiet().Style(s.PaddingX(4))
	b.Children(trigger)
	b.OnClick(func() {
		defer app.Bump()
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
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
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
	b := cc.CurrentAgentControls()
	// TODO(mygo 1.0): picker no longer takes a context: give the key to the element it makes with .Key
	app.picker(&app.modelOpen, 280, func() {
		ui.Text(b.ModelLabel(b.Model())).Style(s.FontSize(12), s.FontWeight(500))
		widgets.Icon("chevron-down", 12, widgets.Faint)
	}, func() {
		ui.Text(tr("Model")).Style(s.FontWeight(600))
		app.choiceList(b.ModelChoices(), b.Model(), func(v string) string { return b.ModelLabel(v) }, func(v string) { b.SetModel(v); app.modelOpen = false })
	})
}

func (app *App) effortPicker() {
	cc := app.C
	b := cc.CurrentAgentControls()
	// TODO(mygo 1.0): picker no longer takes a context: give the key to the element it makes with .Key
	app.picker(&app.effortOpen, 220, func() {
		ui.Text(tr(textutil.FirstNonEmpty(b.Effort(), "Default effort"))).Style(s.TextColor(widgets.Muted), s.FontSize(12))
		widgets.Icon("chevron-down", 12, widgets.Faint)
	}, func() {
		ui.Text(tr("Thinking")).Style(s.FontWeight(600))
		app.choiceList(b.EffortChoices(), b.Effort(), func(v string) string { return tr(textutil.FirstNonEmpty(v, "Default")) }, func(v string) { b.SetEffort(v); app.effortOpen = false })
	})
}

func (app *App) agentPicker() {

	opened := app.boundBool(func() bool { return app.agentOpen }, func(value bool) { app.agentOpen = value })
	cc := app.C
	agent := cc.CurrentAgent()
	name := model.AgentName(agent)
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For

	// The agent is fixed once a conversation has its first message.
	b := widgets.Quiet().Style(s.PaddingX(4)).Disabled(cc.Current().ID != 0)
	b.Children(func() {
		widgets.AgentIcon(agent, 18)
		ui.Text(name)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if speed := cc.AgentSpeedBadge(agent); speed != "" {
			ui.Text(speed).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(widgets.Muted))
		}
		if cc.Current().ID == 0 {
			widgets.Icon("chevron-down", 12, widgets.Muted)
		}
	})
	b.OnClick(func() {
		defer app.Bump()
		opened.Set(!opened.Peek())
	})
	// TODO(mygo 1.0): ui.PopoverBase takes a signal in 1.0, not a pointer: keep app.agentOpen in a *ui.Signal and pass it
	ui.PopoverBase(b, opened, func(p ui.Element) {
		p.Style(s.Width(200), s.Padding(5), s.Gap(1), s.Background(widgets.Canvas), s.BorderWidth(1), s.BorderColor(widgets.Border), s.Radius(12), s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: widgets.Shadow}), widgets.PopoverMotion)
		ui.Text(tr("Agents")).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(widgets.Muted), s.Padding(5, 9, 5, 9))
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, id := range cc.EnabledAgents() {
			id := id
			selected := id == agent
			item := widgets.Quiet().Key(id).Style(s.Width(s.Fill)).Style(s.Height(34)).Style(s.Gap(10))
			if selected {
				item.Style(s.Background(widgets.SelectedBg))
			}
			item.Children(func() {
				widgets.AgentIcon(id, 16)
				ui.Text(model.AgentName(id)).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0))
				if speed := cc.AgentSpeedBadge(id); speed != "" {
					ui.Text(speed).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(widgets.Muted))
				}
				if selected {
					ui.Text("✓").Style(s.FontSize(13), s.TextColor(widgets.Muted))
				}
			})
			item.OnClick(func() {
				defer app.Bump()
				cc.State().SetAgent(id)
				opened.Set(false)
			})
		}
	}, ui.Placement{Side: ui.SideTop, Offset: 8, Align: s.Start})
}

func (app *App) permissionsPicker() {

	opened := app.boundBool(func() bool { return app.permissionsOpen }, func(value bool) { app.permissionsOpen = value })
	cc := app.C
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For

	selected := cc.CurrentPermissionPolicy()
	choice := permissionChoiceFor(selected)
	b := widgets.Quiet().Style(s.Width(32)).Style(s.Justify(s.Center)).Style(s.PaddingX(0)).Label(choice.title).Tooltip(choice.title).Style(widgets.HoverColors)
	b.Children(func() {
		widgets.Icon(choice.icon, 15, choice.color)
	})
	b.OnClick(func() {
		defer app.Bump()
		opened.Set(!opened.Peek())
		app.modelOpen, app.effortOpen = false, false
	})
	// TODO(mygo 1.0): ui.PopoverBase takes a signal in 1.0, not a pointer: keep app.permissionsOpen in a *ui.Signal and pass it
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
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, choice := range permissionChoices() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			b := widgets.Quiet().Key(choice.value).Style(s.Width(s.Fill)).Style(s.Height(0)).Style(s.MinHeight(52)).Style(s.Padding(8)).Style(s.Gap(10))
			if choice.value == selected {
				b.Style(s.Background(widgets.SelectedBg))
			}
			b.Children(func() {
				widgets.Icon(choice.icon, 22, choice.color)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					// TODO(mygo 1.0): .TextColor(choice.color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(choice.title).Style(s.FontWeight(600), s.TextColor(choice.color), s.FontSize(13))
					// TODO(mygo 1.0): .TextColor(choice.color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
