package desktopui

import (
	"fmt"

	"miya/internal/appmodel"
	"miya/internal/chat/model"
)

// Conversation choices carry their identity separately from their label.
func (app *App) ThreadChoices(query string) []model.ComposerChoice {
	var out []model.ComposerChoice
	for _, match := range appmodel.MatchingThreadRefs(app.C.ThreadRefProjects(), app.C.State().Active(), query) {
		t := match.Thread
		ref := app.C.ThreadRef(t)
		if !ref.Valid() {
			continue
		}
		out = append(out, model.ComposerChoice{Name: appmodel.ThreadRefTitle(t), Detail: tr("Conversation · ") + model.AgentName(model.ThreadAgent(t)) + " · " + match.ProjectName, Ref: &ref})
	}
	return out
}

func (app *App) HandoffToNewThread() {
	app.HandoffToAgent("")
}

// HandoffToAgent creates a new conversation referencing the current thread,
// optionally pre-selecting targetAgent so cross-agent handoff is one click.
func (app *App) HandoffToAgent(targetAgent string) {
	c := app.C
	t := c.Current()
	ref := c.ThreadRef(t)
	if !ref.Valid() {
		app.setNotice(tr("Available once the session is created"))
		return
	}
	c.NewThread()
	if targetAgent != "" {
		c.SelectThreadAgent(targetAgent)
	}
	title := appmodel.ThreadRefTitle(t)
	c.RememberDraft(model.ReferenceText(ref, title) + " ")
	c.PrefetchReference(ref)
	app.Section = ""
	app.focusComposer = true
	if targetAgent != "" {
		app.setNotice(fmt.Sprintf(tr("Handed off \"%s\" to %s: describe the task and send"), title, model.AgentName(targetAgent)))
	} else {
		app.setNotice(tr("Referenced conversation \"") + title + tr("\": choose an agent, describe the task, and send"))
	}
	app.Bump()
}

// ContinueInFreshThread opens a fresh conversation anchored to the current
// thread with a concise continuation prompt so heavy context windows can be
// reset cleanly without losing decisions or file context.
func (app *App) ContinueInFreshThread() {
	c := app.C
	t := c.Current()
	ref := c.ThreadRef(t)
	if !ref.Valid() {
		app.setNotice(tr("Available once the session is created"))
		return
	}
	agentID := model.ThreadAgent(t)
	title := appmodel.ThreadRefTitle(t)
	c.NewThread()
	if agentID != "" {
		c.SelectThreadAgent(agentID)
	}
	prompt := model.ReferenceText(ref, title) + " " + tr("Continue this work in a fresh context. First summarize key decisions, modified files, and remaining steps, then proceed.")
	c.RememberDraft(prompt)
	c.PrefetchReference(ref)
	app.Section = ""
	app.focusComposer = true
	app.setNotice(tr("Prepared continuation draft in a fresh conversation"))
	app.Bump()
}
