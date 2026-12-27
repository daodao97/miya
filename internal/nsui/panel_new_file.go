package nsui

import (
	"path"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"miya/internal/nswidgets"
	projectfiles "miya/internal/project/files"
)

type newFileDraft struct {
	dir  string
	name *core.Signal[string]
	err  *core.Signal[string]
	busy *core.Signal[bool]
}

func (p *panel) startNewFile(dir string) {
	if p.cwd.GetUntracked() == "" {
		return
	}
	if cur := p.newFile.GetUntracked(); cur != nil && (cur.busy.GetUntracked() || cur.dir == dir) {
		return
	}
	p.newFile.Set(&newFileDraft{
		dir:  dir,
		name: core.NewSignal(p.cx, ""),
		err:  core.NewSignal(p.cx, ""),
		busy: core.NewSignal(p.cx, false),
	})
}

func (p *panel) newFileView(cx *core.Scope, draft *newFileDraft) core.Node {
	colors := nswidgets.ColorsOf(cx)
	dir := draft.dir
	if dir == "" {
		dir = p.cwd.GetUntracked()
	}
	cancel := func() {
		if !draft.busy.GetUntracked() {
			p.newFile.Set(nil)
		}
	}
	submit := func() {
		p.createFile(draft)
	}
	cx.OnKey("escape", cancel)
	return core.View{
		TestID: "panel-new-file",
		StyleFunc: func() core.Style {
			return core.Style{
				Padding:      core.Symmetric(8, 10),
				Gap:          6,
				Borders:      core.Edges{Bottom: 1},
				BorderColors: core.EdgeColors{Bottom: colors.Line()},
				FlexShrink:   core.NoShrink,
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					nswidgets.Icon("folder", 14, colors.Muted),
					core.Text{Content: dir, MaxLines: 1, StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: colors.Muted(), FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
					}},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					ui.Input{
						TestID:      "new-file-name",
						Label:       tr("File name"),
						Placeholder: tr("File name"),
						Value:       draft.name.Get,
						OnChange: func(v string) {
							draft.name.Set(v)
							draft.err.Set("")
						},
						OnSubmit:  func(string) { submit() },
						Disabled:  draft.busy.Get,
						AutoFocus: true,
						Style:     core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					},
					ui.IconButton{
						TestID:   "new-file-cancel",
						Icon:     nswidgets.IconOf("x"),
						Label:    tr("Cancel"),
						Size:     28,
						IconSize: 15,
						Disabled: draft.busy.Get,
						OnPress:  cancel,
					},
					core.Show{
						When: draft.busy.Get,
						Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 14} },
						Else: func(*core.Scope) core.Node {
							return ui.IconButton{
								TestID:   "new-file-create",
								Icon:     nswidgets.IconOf("check"),
								Label:    tr("Create"),
								Size:     28,
								IconSize: 15,
								Disabled: func() bool { return strings.TrimSpace(draft.name.Get()) == "" },
								OnPress:  submit,
							}
						},
					},
				},
			},
			core.Show{When: func() bool { return draft.err.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID:      "new-file-error",
					ContentFunc: draft.err.Get,
					StyleFunc:   func() core.Style { return core.Style{FontSize: 12, Color: colors.Danger()} },
				}
			}},
		},
	}
}

func (p *panel) createFile(draft *newFileDraft) {
	name := strings.TrimSpace(draft.name.GetUntracked())
	if draft.busy.GetUntracked() || name == "" {
		return
	}
	draft.busy.Set(true)
	draft.err.Set("")
	root, dir := p.cwd.GetUntracked(), draft.dir
	files := p.host.WorkspaceFiles()
	go func() {
		err := files.CreateFile(root, dir, name)
		p.cx.Post(func() {
			draft.busy.Set(false)
			if err != nil {
				draft.err.Set(err.Error())
				return
			}
			p.newFile.Set(nil)
			if p.cwd.GetUntracked() != root {
				return
			}
			if dir != "" {
				p.expanded[dir] = true
			}
			p.loadDir(dir)
			if p.find(surfaceReview) != nil {
				p.refreshDiff()
			}
			if p.onRepoChanged != nil {
				p.onRepoChanged(root)
			}
			rel := path.Join(dir, name)
			if p.selected.GetUntracked() == "" && projectfiles.ImageFileKind(rel) != "bitmap" {
				p.openFile(rel)
				if ed := p.editors[rel]; ed != nil {
					ed.preview.Set(false)
				}
			}
		})
	}()
}
