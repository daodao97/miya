package nsui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/nschat"
	"miya/internal/nswidgets"
	svcproto "miya/internal/service/protocol"
)

func editBody(m model.Message) string {
	var lines []string
	for _, l := range strings.Split(model.ImagePlaceholder.ReplaceAllString(msgfmt.Message(m).Content, ""), "\n") {
		if !strings.HasPrefix(l, "📎 ") {
			lines = append(lines, l)
		}
	}
	body, _ := model.SplitReferenceContext(strings.TrimSpace(strings.Join(lines, "\n")))
	return body
}

func (d *desktopComposer) userContent(cx *core.Scope, get func() model.Message, body core.Node) core.Node {
	msgID := core.Untracked(cx, func() int { return get().ID })
	id := strconv.Itoa(msgID)
	editing := core.NewSignal(cx, false)
	text := core.NewSignal(cx, "")
	restorePreview := core.NewSignalFunc(cx, svcproto.RestorePreview{}, nil)
	restoreFiles := core.NewSignal(cx, false)

	// Reset edits on navigation, including threads with overlapping message IDs.
	owner := core.Untracked(cx, func() int { return d.host.Current().ID })
	inBranch := Live(func() bool {
		cur := d.host.Current()
		return cur.ID == owner && d.host.CanEditInBranch(cur, get())
	})
	editable := Live(func() bool {
		cur := d.host.Current()
		if cur.ID != owner {
			return false
		}
		return d.host.CanEditInBranch(cur, get()) || d.host.CanRewind(cur, get())
	})
	forkable := Live(func() bool {
		cur := d.host.Current()
		return cur.ID == owner && cur.ID != 0 && !cur.Loading && msgID != 0
	})

	startEdit := func() {
		text.Set(editBody(get()))
		restorePreview.Set(svcproto.RestorePreview{})
		restoreFiles.Set(false)
		editing.Set(true)
		if inBranch() || owner == 0 || msgID == 0 {
			return
		}
		fetch := d.host.RestorePreviewFetch(owner, msgID)
		if fetch == nil {
			return
		}
		go func() {
			preview := fetch()
			cx.Post(func() {
				if editing.GetUntracked() {
					restorePreview.Set(preview)
				}
			})
		}()
	}

	save := func() {
		val := text.GetUntracked()
		if !editable() || strings.TrimSpace(val) == "" {
			return
		}
		if inBranch() {
			branchID, err := d.host.EditInBranch(owner, msgID, val)
			if err != nil {
				d.notice.Set(err.Error())
				return
			}
			editing.Set(false)
			d.host.SelectThread(model.Thread{ID: branchID})
			d.notice.Set("")
			return
		}
		preview := restorePreview.GetUntracked()
		restore := restoreFiles.GetUntracked() && preview.Available && preview.BlockedReason == ""
		editing.Set(false)
		if restore {
			d.host.RewindWithRestore(owner, msgID, val, true)
		} else {
			d.host.Rewind(owner, msgID, val)
		}
	}

	return core.Dynamic(func(cx *core.Scope) core.Node {
		colors := nswidgets.ColorsOf(cx)
		if editing.Get() && editable() {
			cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() { editing.Set(false) })
			branch := inBranch()
			sendLabel := tr("Send")
			if branch {
				sendLabel = tr("Send in new branch")
			}
			var note core.Node
			if branch {
				note = nswidgets.MutedText(cx, func() string {
					return tr("Start a new branch just before this message. The original conversation is preserved.")
				})
			} else {
				note = core.Dynamic(func(cx *core.Scope) core.Node {
					preview := restorePreview.Get()
					if preview.Available && len(preview.Files) > 0 {
						blocked := preview.BlockedReason != ""
						restoreLabel := fmt.Sprintf(tr("Also restore %d modified files to before this message"), len(preview.Files))
						if len(preview.Files) == 1 {
							restoreLabel = fmt.Sprintf(tr("Also restore %s to before this message"), filepath.Base(preview.Files[0]))
						}
						nodes := []core.Node{
							ui.Checkbox{
								TestID:   "edit-restore-files-" + id,
								Label:    restoreLabel,
								Checked:  restoreFiles.Get,
								OnChange: restoreFiles.Set,
								Disabled: func() bool { return blocked },
							},
						}
						if blocked {
							nodes = append(nodes, core.Text{
								Content:   tr("Another conversation in this repository is running; files cannot be restored right now."),
								StyleFunc: func() core.Style { return core.Style{FontSize: 11, Color: colors.WarnInk()} },
							})
						} else if len(preview.Files) > 1 {
							shown := make([]string, 0, min(4, len(preview.Files)))
							for _, p := range preview.Files[:min(4, len(preview.Files))] {
								shown = append(shown, filepath.Base(p))
							}
							summary := strings.Join(shown, ", ")
							if len(preview.Files) > 4 {
								summary += fmt.Sprintf(" +%d", len(preview.Files)-4)
							}
							nodes = append(nodes, nswidgets.MutedText(cx, func() string { return summary }))
						}
						return core.View{Style: core.Style{Gap: 4}, Children: nodes}
					}
					return nswidgets.MutedText(cx, func() string {
						return tr("Restart from this message. Later messages will be deleted. Miya will not undo file changes already made.")
					})
				})
			}
			return core.View{TestID: "editing-message-" + id, StyleFunc: nswidgets.CardStyle(cx), Children: []core.Node{
				nschat.ReferenceInput{ReferenceTitle: d.referenceTitle, Input: core.Input{TestID: "edit-message-input-" + id, Label: tr("Edit message"), Value: text.Get, OnChange: text.Set, AutoFocus: true, Multiline: true, SubmitBehavior: core.SubmitBehaviorSubmit, OnSubmit: func(string) { save() }, Style: core.Style{MinHeight: core.Pt(60), FontSize: 13}}},
				note,
				settingsActions(
					ui.Button{Text: tr("Cancel"), TestID: "edit-cancel-" + id, OnPress: func() { editing.Set(false) }},
					ui.Button{Text: sendLabel, TestID: "edit-send-" + id, OnPress: save, Disabled: func() bool { return strings.TrimSpace(text.Get()) == "" }},
				),
			}}
		}
		hovered := core.NewSignal(cx, false)
		return core.View{Style: core.Style{Gap: 4, MinWidth: core.Pt(0)},
			OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
			OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
			Children: []core.Node{body, core.Show{When: func() bool { return editable() || forkable() }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, Height: core.Pt(24), Gap: 4, JustifyContent: core.JustifyEnd, AlignItems: core.AlignCenter}, Children: []core.Node{
					core.Show{When: hovered.Get, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter}, Children: []core.Node{
							core.Show{When: forkable, Then: func(*core.Scope) core.Node {
								return ui.Tooltip{
									Text: tr("Fork conversation from here"),
									Trigger: ui.IconButton{
										TestID: "fork-message-" + id, Label: tr("Fork conversation"), Icon: nswidgets.IconOf("git-branch"),
										Size: 24, IconSize: 14, Tint: colors.Muted,
										OnPress: func() {
											if _, err := d.host.ForkThread(owner, msgID); err != nil {
												d.notice.Set(err.Error())
											} else {
												d.notice.Set("")
											}
										},
									},
								}
							}},
							core.Show{When: editable, Then: func(*core.Scope) core.Node {
								tip := func() string {
									if inBranch() {
										return tr("Edit in a new branch")
									}
									return tr("Edit and resend")
								}
								return ui.Tooltip{
									TextFunc: tip,
									Trigger: ui.IconButton{
										TestID: "edit-message-" + id, Label: tr("Edit message"), Icon: nswidgets.IconOf("edit"),
										Size: 24, IconSize: 14, Tint: colors.Muted, OnPress: startEdit,
									},
								}
							}},
						}}
					}},
				}}
			}}},
		}
	})
}
