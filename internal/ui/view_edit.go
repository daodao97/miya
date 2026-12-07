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
	svcproto "miya/internal/service/protocol"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

// userGroupView shows a user message, with an edit button while the pointer
// is on it when its agent can send it again.
func (app *App) userGroupView(g msgfmt.MessageGroup) {

	m := g.Messages[0]
	// The phone holds no agent to rewind with.
	cur := app.C.Current()
	editable := !app.Mobile && app.C.CanRewind(cur, m)
	forkable := !app.Mobile && cur.ID != 0 && !cur.Loading
	col := ui.Column().Style(s.Width(s.Fill), s.Gap(4))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hovered := ui.NewSignal(false)
	col.OnHover(hovered.Set)
	col.Children(func() {
		if g.ShowTimestamp {
			ui.Text(msgfmt.FormatMessageTimestamp(g.Timestamp)).Style(s.AlignSelf(s.End), s.TextColor(widgets.Muted), s.FontSize(11))
		}
		if app.Editing == m.ID && editable {
			// TODO(mygo 1.0): editMessageView no longer takes a context: give the key to the element it makes with .Key
			app.editMessageView(m)
			return
		}
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		app.MessageView(m, false)
		if !editable && !forkable {
			return
		}
		ui.Row().Style(s.Height(24), s.Gap(4), s.Justify(s.End)).Children(func() {
			ui.Show(hovered.Get, func() {
				if forkable {
					fb := widgets.Quiet().Key("fork-message").Style(s.Width(24), s.Height(24)).Style(s.PaddingX(4)).Style(s.Justify(s.Center)).Label(tr("Fork conversation")).Tooltip(tr("Fork conversation from here"))
					fb.Children(func() { widgets.Icon("git-branch", 14, widgets.Muted) })
					fb.OnClick(func() {
						defer app.Bump()
						if id, err := app.C.ForkThread(cur.ID, m.ID); err != nil {
							app.Notice = err.Error()
						} else if id != 0 {
							app.ListFor(id).ScrollToEnd()
						}
					})
				}
				if editable {
					b := widgets.Quiet().Key("edit-message").Style(s.Width(24), s.Height(24)).Style(s.PaddingX(4)).Style(s.Justify(s.Center)).Label(tr("Edit message")).Tooltip(tr("Edit and resend"))
					b.Children(func() { widgets.Icon("edit", 14, widgets.Muted) })
					b.OnClick(func() {
						defer app.Bump()
						app.StartEdit(m)
						app.Bump()
					})
				}
			})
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

func (app *App) editMessageView(m model.Message) {

	ui.Column().Style(s.AlignSelf(s.End), s.Width(s.Fill), s.MaxWidth(560), s.Background(widgets.Bubble), s.Radius(16), s.Padding(12), s.Gap(8)).Children(func() {
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		in := app.ThreadInput(&app.editInput, app.EditText, strconv.Itoa(m.ID), tr("Edit message"), "", 13, 536, 1, 12, func(text string) { app.EditText = text }).AutoFocus()
		in.OnShortcut(0, ui.KeyEnter, func() {
			app.submitEdit(m)
		})
		in.OnShortcut(0, ui.KeyEscape, func() {
			app.Editing = 0
		})
		preview := app.editRestorePreview
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if preview.Available && len(preview.Files) > 0 {
			blocked := preview.BlockedReason != ""
			restoreLabel := fmt.Sprintf(tr("Also restore %d modified files to before this message"), len(preview.Files))
			if len(preview.Files) == 1 {
				restoreLabel = fmt.Sprintf(tr("Also restore %s to before this message"), filepath.Base(preview.Files[0]))
			}
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep app.EditRestoreFiles in a *ui.Signal and pass it
			cb := ui.Checkbox(widgets.ValueSignal(&app.EditRestoreFiles), restoreLabel).Key("restore-files").Disabled(blocked)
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
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			// TODO(mygo 1.0): this handler changes app.Editing, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(tr("Cancel")).Key("cancel").OnClick(func() {
				defer app.Bump()
				app.Editing = 0
			})
			ui.PrimaryButton(tr("Send")).Key("send").Disabled(strings.TrimSpace(app.EditText) == "").OnClick(func() {
				defer app.Bump()
				app.submitEdit(m)
			})
		})
	})
}
