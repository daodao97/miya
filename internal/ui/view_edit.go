package desktopui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	conversation "miya/internal/chat/view"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type messageEdit struct {
	threadID, messageID int
	inBranch            bool
	input               conversation.InlineThreadInput
	restore             *ui.Signal[svcproto.RestorePreview]
	restoreFiles        *ui.Signal[bool]
}

func (app *App) editing() *ui.Signal[*messageEdit] {
	if app.editSession == nil {
		app.editSession = ui.NewSignal[*messageEdit](nil)
	}
	return app.editSession
}

// userGroupView shows the user's message and its in-place editor.
func (app *App) userGroupView(g msgfmt.MessageGroup) {
	m := g.Messages[0]
	threadID := ui.Untrack(func() int { return app.C.Current().ID })
	editing := app.editing()
	hovered := ui.NewSignal(false)
	type rowState struct {
		edit               *messageEdit
		editable, forkable bool
		inBranch           bool
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).OnHover(hovered.Set).Children(func() {
		if g.ShowTimestamp {
			ui.Text(msgfmt.FormatMessageTimestamp(g.Timestamp)).Style(s.AlignSelf(s.End), s.TextColor(widgets.Muted), s.FontSize(11))
		}
		ui.DynamicOn(func() rowState {
			cur := app.C.Current()
			inBranch := !app.Mobile && app.C.CanEditInBranch(cur, m)
			editable := inBranch || (!app.Mobile && app.C.CanRewind(cur, m))
			forkable := !app.Mobile && cur.ID != 0 && !cur.Loading
			edit := editing.Get()
			if !editable || edit == nil || edit.threadID != threadID || edit.messageID != m.ID || edit.inBranch != inBranch {
				edit = nil
			}
			return rowState{edit, editable, forkable, inBranch}
		}, func(state rowState) {
			if state.edit != nil {
				app.editMessageView(state.edit)
				return
			}
			app.MessageView(m, false)
			if !state.editable && !state.forkable {
				return
			}
			ui.Row().Style(s.Height(24), s.Gap(4), s.Justify(s.End)).Children(func() {
				ui.Show(hovered.Get, func() {
					if state.forkable {
						fb := widgets.Quiet().Key("fork-message").Style(s.Width(24), s.Height(24), s.PaddingX(4), s.Justify(s.Center)).Label(tr("Fork conversation")).Tooltip(tr("Fork conversation from here"))
						fb.Children(func() { widgets.Icon("git-branch", 14, widgets.Muted) })
						fb.OnClick(func() {
							defer app.Bump()
							if id, err := app.C.ForkThread(threadID, m.ID); err != nil {
								app.Notice = err.Error()
							} else if id != 0 {
								app.ListFor(id).ScrollToEnd()
							}
						})
					}
					if state.editable {
						tip := tr("Edit and resend")
						if state.inBranch {
							tip = tr("Edit in a new branch")
						}
						b := widgets.Quiet().Key("edit-message").Style(s.Width(24), s.Height(24), s.PaddingX(4), s.Justify(s.Center)).Label(tr("Edit message")).Tooltip(tip)
						b.Children(func() { widgets.Icon("edit", 14, widgets.Muted) })
						b.OnClick(func() { app.StartEdit(m) })
					}
				})
			})
		})
	})
}

// StartEdit opens the editor immediately and loads the file restore option
// independently of the draft.
func (app *App) StartEdit(m model.Message) {
	cur := app.C.Current()
	edit := &messageEdit{
		threadID:     cur.ID,
		messageID:    m.ID,
		inBranch:     app.C.CanEditInBranch(cur, m),
		restore:      ui.NewSignalFunc(svcproto.RestorePreview{}, nil),
		restoreFiles: ui.NewSignal(false),
	}
	app.EditText = app.draftOf(m)
	editing := app.editing()
	editing.Set(edit)
	if edit.inBranch || edit.threadID == 0 || edit.messageID == 0 {
		return
	}
	host := app.C
	fetch := host.RestorePreviewFetch(edit.threadID, edit.messageID)
	if fetch == nil {
		return
	}
	uiruntime.GoAsync(func() {
		preview := fetch()
		host.Dispatch(func() {
			if editing.Peek() == edit {
				edit.restore.Set(preview)
			}
		})
	})
}

// draftOf is a user message's text as the person wrote it in the composer.
func (app *App) draftOf(m model.Message) string {
	content := msgfmt.WithoutBotIntro(msgfmt.Message(m).Content)
	var keep []string
	for _, l := range strings.Split(model.ImagePlaceholder.ReplaceAllString(content, ""), "\n") {
		if !strings.HasPrefix(l, "📎 ") {
			keep = append(keep, l)
		}
	}
	body, _ := model.SplitReferenceContext(strings.TrimSpace(strings.Join(keep, "\n")))
	return body
}

func (app *App) submitEdit(edit *messageEdit) {
	text := app.EditText
	if app.editing().Peek() != edit || app.C.Current().ID != edit.threadID || strings.TrimSpace(text) == "" {
		return
	}
	if edit.inBranch {
		id, err := app.C.EditInBranch(edit.threadID, edit.messageID, text)
		if err != nil {
			app.setNotice(err.Error())
			return
		}
		app.editing().Set(nil)
		app.C.SelectThread(model.Thread{ID: id})
		app.ListFor(id).ScrollToEnd()
		app.setNotice("")
		return
	}
	preview := edit.restore.Peek()
	restore := edit.restoreFiles.Peek() && preview.Available && preview.BlockedReason == ""
	app.editing().Set(nil)
	app.C.RewindWithRestore(edit.threadID, edit.messageID, text, restore)
}

func (app *App) editMessageView(edit *messageEdit) {
	ui.Column().Style(s.AlignSelf(s.End), s.Width(s.Fill), s.MaxWidth(560), s.Background(widgets.Bubble), s.Radius(16), s.Padding(12), s.Gap(8)).Children(func() {
		canSend := ui.NewSignal(strings.TrimSpace(app.EditText) != "")
		cancel := func() { app.editing().Set(nil) }
		edit.input.OnKey = func(key ui.Key, mods ui.Modifiers) bool {
			if mods != 0 {
				return false
			}
			switch key {
			case ui.KeyEnter:
				app.submitEdit(edit)
			case ui.KeyEscape:
				cancel()
			default:
				return false
			}
			return true
		}
		app.ThreadInput(&edit.input, app.EditText, strconv.Itoa(edit.messageID), tr("Edit message"), "", 13, 536, 1, 12, func(text string) {
			app.EditText = text
			canSend.Set(strings.TrimSpace(text) != "")
		}).AutoFocus()
		send := tr("Send")
		if edit.inBranch {
			ui.Text(tr("Start a new branch just before this message. The original conversation is preserved.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
			send = tr("Send in new branch")
		} else {
			ui.Dynamic(func() { editRestoreView(edit) })
		}
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(tr("Cancel")).Key("cancel").OnClick(cancel)
			ui.PrimaryButton(send).Key("send").Disabled(func() bool { return !canSend.Get() }).OnClick(func() { app.submitEdit(edit) })
		})
	})
}

func editRestoreView(edit *messageEdit) {
	preview := edit.restore.Get()
	if preview.Available && len(preview.Files) > 0 {
		blocked := preview.BlockedReason != ""
		restoreLabel := fmt.Sprintf(tr("Also restore %d modified files to before this message"), len(preview.Files))
		if len(preview.Files) == 1 {
			restoreLabel = fmt.Sprintf(tr("Also restore %s to before this message"), filepath.Base(preview.Files[0]))
		}
		cb := ui.Checkbox(edit.restoreFiles, restoreLabel).Key("restore-files").Disabled(blocked)
		if blocked {
			cb.Tooltip(preview.BlockedReason)
		}
		if blocked {
			ui.Text(tr("Another conversation in this repository is running; files cannot be restored right now.")).Style(s.FontSize(11), s.TextColor(widgets.WarnInk))
		} else if len(preview.Files) > 1 {
			shown := make([]string, 0, min(4, len(preview.Files)))
			for _, p := range preview.Files[:min(4, len(preview.Files))] {
				shown = append(shown, filepath.Base(p))
			}
			summary := strings.Join(shown, ", ")
			if len(preview.Files) > 4 {
				summary += fmt.Sprintf(" +%d", len(preview.Files)-4)
			}
			ui.Text(summary).Style(s.FontSize(11), s.TextColor(widgets.Muted))
		}
	} else {
		ui.Text(tr("Restart from this message. Later messages will be deleted. Miya will not undo file changes already made.")).Style(s.FontSize(11), s.TextColor(widgets.Muted))
	}
}
