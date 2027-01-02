package desktopui

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
	"miya/internal/widgets"
)

type compareAgentsDialog struct {
	Open       bool
	LeftAgent  string
	RightAgent string
	Prompt     string
	IncludeRef bool
	Err        string
}

// OpenCompareAgents opens the side-by-side multi-agent comparison dialog.
func (app *App) OpenCompareAgents() {
	avail := app.C.AvailableAgents()
	if len(avail) < 2 {
		app.setNotice(tr("Enable at least two agents in Settings to compare side by side"))
		app.Bump()
		return
	}
	left := app.C.CurrentAgent()
	if !slices.Contains(avail, left) {
		left = avail[0]
	}
	right := ""
	for _, id := range avail {
		if id != left {
			right = id
			break
		}
	}
	cur := app.C.Current()
	hasRef := cur.ID != 0 && app.C.ThreadRef(cur).Valid()
	app.closeMenus()
	app.CompareDialog = compareAgentsDialog{
		Open:       true,
		LeftAgent:  left,
		RightAgent: right,
		Prompt:     strings.TrimSpace(app.C.State().Draft()),
		IncludeRef: hasRef,
	}
	app.Bump()
}

// RunCompareAgents opens a 2-column split workspace, starts one conversation
// per chosen agent, and submits the exact same prompt to both simultaneously
// so replies, tool runs, and diffs stream side by side.
func (app *App) RunCompareAgents(leftAgent, rightAgent, prompt string, includeRef bool) (int, int) {
	prompt = strings.TrimSpace(prompt)
	if leftAgent == "" || rightAgent == "" || prompt == "" {
		return 0, 0
	}
	finalPrompt := prompt
	if includeRef {
		cur := app.C.Current()
		ref := app.C.ThreadRef(cur)
		if cur.ID != 0 && ref.Valid() {
			finalPrompt = model.ReferenceText(ref, appmodel.ThreadRefTitle(cur)) + " " + prompt
			app.C.PrefetchReference(ref)
		}
	}

	cwd := app.C.State().Cwd
	layout := app.ensurePanes()
	layout.ResetSingle(0, cwd)
	leftLeaf := layout.Active()
	if leftLeaf == nil {
		return 0, 0
	}
	rightLeaf := layout.Split(leftLeaf.ID, SplitHorizontal, 0, cwd)
	if rightLeaf == nil {
		return 0, 0
	}

	// Start left pane conversation & send prompt.
	layout.ActiveID = leftLeaf.ID
	app.C.NewThread()
	app.C.SelectThreadAgent(leftAgent)
	leftID := app.C.SendPrompt(finalPrompt)
	leftLeaf.ThreadID = leftID

	// Start right pane conversation & send the exact same prompt.
	layout.ActiveID = rightLeaf.ID
	app.C.NewThread()
	app.C.SelectThreadAgent(rightAgent)
	rightID := app.C.SendPrompt(finalPrompt)
	rightLeaf.ThreadID = rightID

	// Focus left pane when started cleanly so both panes remain visible and live.
	if leftID != 0 {
		layout.ActiveID = leftLeaf.ID
		app.activatePaneLocked(leftLeaf)
	} else if rightID != 0 {
		layout.ActiveID = rightLeaf.ID
		app.activatePaneLocked(rightLeaf)
	}
	app.C.RememberDraft("")
	app.Section = ""
	app.CompareDialog.Open = false
	app.CompareDialog.Err = ""
	app.setNotice(fmt.Sprintf(tr("Comparing %s and %s side by side"), model.AgentName(leftAgent), model.AgentName(rightAgent)))
	app.bumpPaneTree()
	app.Bump()
	return leftID, rightID
}

func (app *App) compareAgentsView() {
	d := &app.CompareDialog
	app.nativeModalSheet(nativeSheetSpec{
		Key:    "compare-agents-dialog",
		Title:  tr("Compare agents side by side"),
		Width:  600,
		Height: 440,
		Open:   func() bool { return d.Open },
		Close:  func() { d.Open = false },
		Content: func(close func()) {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(tr("Compare agents side by side")).Style(s.FontSize(17), s.FontWeight(600))
					ui.Text(tr("Send the same prompt to two agents simultaneously in split panes.")).Style(s.FontSize(12), s.TextColor(widgets.Muted))
				})
				widgets.ToolButton("x", tr("Close")).Key("compare-close").OnClick(close)
			})

		avail := app.C.AvailableAgents()
		promptSig := ui.NewSignal(d.Prompt)
		leftSig := ui.NewSignal(d.LeftAgent)
		rightSig := ui.NewSignal(d.RightAgent)
		includeRefSig := ui.NewSignal(d.IncludeRef)
		errSig := ui.NewSignal(d.Err)

		submit := func() {
			p := strings.TrimSpace(promptSig.Peek())
			if p == "" {
				errSig.Set(tr("Enter a prompt to compare"))
				return
			}
			l, r := leftSig.Peek(), rightSig.Peek()
			if l == "" || r == "" {
				errSig.Set(tr("Select two agents"))
				return
			}
			d.LeftAgent, d.RightAgent, d.Prompt, d.IncludeRef = l, r, p, includeRefSig.Peek()
			app.RunCompareAgents(l, r, p, includeRefSig.Peek())
		}

		renderAgentGroup := func(title, keyPrefix string, sig *ui.Signal[string]) {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(6), s.Padding(10, 12), s.Radius(10), s.Background(widgets.Subtle), s.BorderWidth(1), s.BorderColor(widgets.Line)).Children(func() {
				ui.Text(title).Style(widgets.EyebrowLabel(11), s.FontWeight(600), s.TextColor(widgets.Faint))
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
					for _, id := range avail {
						id := id
						ui.DynamicOn(func() bool { return sig.Get() == id }, func(selected bool) {
							pill := widgets.Quiet().Key(keyPrefix+":"+id).Label(model.AgentName(id)).Checked(selected).Style(
								s.Height(30), s.Padding(0, 9), s.Gap(6), s.Radius(8),
								s.BorderWidth(1), s.BorderColor(widgets.Line), widgets.HoverColors,
							)
							if selected {
								pill.Style(s.Background(widgets.NavigationSelection), s.BorderColor(widgets.Accent))
							} else {
								pill.Style(s.Background(widgets.Panel))
							}
							pill.Children(func() {
								widgets.AgentIcon(id, 15)
								ui.Text(model.AgentName(id)).Style(s.FontSize(12), s.FontWeight(s.Weight(map[bool]int{true: 600, false: 400}[selected])), s.TextColor(widgets.Ink), s.SingleLine(true))
							})
							pill.OnClick(func() {
								sig.Set(id)
								errSig.Set("")
							})
						})
					}
				})
			})
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			renderAgentGroup(tr("Left pane"), "compare-left", leftSig)
			renderAgentGroup(tr("Right pane"), "compare-right", rightSig)
		})

		ta := ui.TextArea(promptSig).Lines(3, 8).Placeholder(tr("Describe the task to run on both agents…"))
		ta.Key("compare-prompt").Label(tr("Prompt")).Style(s.Width(s.Fill)).AutoFocus()
		ta.OnChange(func() {
			d.Prompt = promptSig.Peek()
			if errSig.Peek() != "" {
				errSig.Set("")
			}
		})
		ta.OnShortcut(ui.Cmd, ui.KeyEnter, submit)
		ta.OnShortcut(0, ui.KeyEscape, close)

		cur := app.C.Current()
		if cur.ID != 0 && app.C.ThreadRef(cur).Valid() {
			label := fmt.Sprintf(tr("Reference current conversation (%s)"), appmodel.ThreadRefTitle(cur))
			ui.Checkbox(includeRefSig, label).Key("compare-include-ref").Label(tr("Reference current conversation")).Style(
				s.AlignSelf(s.Start), s.FontSize(12), s.Padding(2, 0),
			)
		}

		ui.DynamicOn(errSig.Get, func(msg string) {
			if msg == "" {
				return
			}
			ui.Text(msg).Role(ui.RoleAlert).Style(s.FontSize(12), s.TextColor(widgets.Danger))
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			widgets.MutedText(platformShortcutText(tr("⌘Enter to run"))).Style(s.FontSize(11))
			ui.Spacer()
			ui.Button(tr("Cancel")).Key("compare-cancel").OnClick(close)
			ui.PrimaryButton(tr("Compare side by side")).Key("compare-run").OnClick(submit)
		})
		},
	})
}
