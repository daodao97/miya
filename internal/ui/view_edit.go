package desktopui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// userGroupView shows a user message, with an edit button while the pointer
// is on it when its agent can send it again.
func (app *App) userGroupView(c *ui.Context, g msgfmt.MessageGroup) {
	m := g.Messages[0]
	// The phone holds no agent to rewind with.
	cur := app.C.Current()
	editable := !app.Mobile && app.C.CanRewind(cur, m)
	forkable := !app.Mobile && cur.ID != 0 && !cur.Loading
	col := ui.Column(c).FillWidth().Gap(4)
	hovered := col.Hovered()
	col.Children(func() {
		if g.ShowTimestamp {
			ui.Text(c, msgfmt.FormatMessageTimestamp(g.Timestamp)).AlignSelf(ui.End).TextColor(widgets.Muted).FontSize(11)
		}
		if app.Editing == m.ID && editable {
			app.editMessageView(c.Key("edit"), m)
			return
		}
		app.MessageView(c.Key(msgfmt.MessageViewKey(m)), m, false)
		if !editable && !forkable {
			return
		}
		ui.Row(c).Height(24).Gap(4).Justify(ui.End).Children(func() {
			if !hovered {
				return
			}
			if forkable {
				fb := widgets.Quiet(c.Key("fork-message")).Size(24, 24).PaddingX(4).Justify(ui.Center).Label(tr("Fork conversation")).Tooltip(tr("Fork conversation from here"))
				fb.Children(func() { widgets.Icon(c, "git-branch", 14, widgets.Muted) })
				if fb.Clicked() {
					if id, err := app.C.ForkThread(cur.ID, m.ID); err != nil {
						app.Notice = err.Error()
					} else if id != 0 {
						app.ListFor(id).ScrollToEnd()
					}
				}
			}
			if editable {
				b := widgets.Quiet(c.Key("edit-message")).Size(24, 24).PaddingX(4).Justify(ui.Center).Label(tr("Edit message")).Tooltip(tr("Edit and resend"))
				b.Children(func() { widgets.Icon(c, "edit", 14, widgets.Muted) })
				if b.Clicked() {
					app.StartEdit(m)
				}
			}
		})
	})
}

// startEdit edits a message's text, without the attachment lines the
// composer added to it.
func (app *App) StartEdit(m model.Message) {
	app.Editing, app.EditText = m.ID, app.draftOf(m)
	app.EditRestoreFiles = false
	app.editRestorePreview = svcproto.RestorePreview{}
	threadID, messageID := app.C.Current().ID, m.ID
	if threadID == 0 || messageID == 0 {
		return
	}
	go func() {
		preview := app.C.PreviewRestoreForMessage(threadID, messageID)
		uiruntime.RunOnMain(func() {
			if app.Editing == messageID && app.C.Current().ID == threadID {
				app.editRestorePreview = preview
			}
		})
	}()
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
	body, _ := app.ThreadReferenceContent(strings.TrimSpace(strings.Join(keep, "\n")))
	return body
}

func (app *App) submitEdit(m model.Message) {
	if strings.TrimSpace(app.EditText) == "" {
		return
	}
	restore := app.EditRestoreFiles && app.editRestorePreview.Available && app.editRestorePreview.BlockedReason == ""
	app.Editing = 0
	app.EditRestoreFiles = false
	app.editRestorePreview = svcproto.RestorePreview{}
	app.C.RewindWithRestore(app.C.Current().ID, m.ID, app.EditText, restore)
}

func (app *App) editMessageView(c *ui.Context, m model.Message) {
	ui.Column(c).AlignSelf(ui.End).FillWidth().MaxWidth(560).Background(widgets.Bubble).Radius(16).Padding(12).Gap(8).Children(func() {
		in := app.ThreadInput(c.Key("input"), &app.editInput, app.EditText, strconv.Itoa(m.ID), tr("Edit message"), "", 13, 536, 1, 12, func(text string) { app.EditText = text }).AutoFocus()
		if in.Shortcut(0, ui.KeyEnter) {
			app.submitEdit(m)
		}
		if in.Shortcut(0, ui.KeyEscape) {
			app.Editing = 0
		}
		preview := app.editRestorePreview
		if preview.Available && len(preview.Files) > 0 {
			blocked := preview.BlockedReason != ""
			restoreLabel := fmt.Sprintf(tr("Also restore %d modified files to before this message"), len(preview.Files))
			if len(preview.Files) == 1 {
				restoreLabel = fmt.Sprintf(tr("Also restore %s to before this message"), filepath.Base(preview.Files[0]))
			}
			cb := ui.Checkbox(c.Key("restore-files"), &app.EditRestoreFiles, restoreLabel).Disabled(blocked)
			if blocked {
				cb.Tooltip(preview.BlockedReason)
			}
			if blocked {
				ui.Text(c, tr("Another conversation in this repository is running; files cannot be restored right now.")).FontSize(11).TextColor(widgets.WarnInk).Wrap()
			} else if len(preview.Files) > 1 {
				shown := make([]string, 0, min(4, len(preview.Files)))
				for _, p := range preview.Files[:min(4, len(preview.Files))] {
					shown = append(shown, filepath.Base(p))
				}
				summary := strings.Join(shown, ", ")
				if len(preview.Files) > 4 {
					summary += fmt.Sprintf(" +%d", len(preview.Files)-4)
				}
				ui.Text(c, summary).FontSize(11).TextColor(widgets.Muted).Wrap()
			}
		} else {
			ui.Text(c, tr("Restart from this message. Later messages will be deleted. Miya will not undo file changes already made.")).FontSize(11).TextColor(widgets.Muted)
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c.Key("cancel"), tr("Cancel")).Clicked() {
				app.Editing = 0
			}
			if ui.PrimaryButton(c.Key("send"), tr("Send")).Disabled(strings.TrimSpace(app.EditText) == "").Clicked() {
				app.submitEdit(m)
			}
		})
	})
}
