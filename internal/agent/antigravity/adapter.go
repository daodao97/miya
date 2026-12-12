// Package antigravity adapts the Antigravity CLI's ACP sessions to Miya.
package antigravity

import (
	"context"
	"slices"
	"time"

	"miya/internal/agent"
	"miya/internal/agent/antigravity/native"
	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	rt "miya/internal/runtime"
	"miya/internal/runtime/tracker"
	"miya/internal/textutil"
	"miya/locales"
)

func tr(s string) string { return locales.T(s) }

type State struct {
	ProfileID, ConfigDir           string
	Binary, Problem, Model, Effort string
	Env                            []string
	Enabled                        bool
}

type Host interface {
	agent.Workspace
	agent.Executions
	State() State
	ThreadIDForSession(string) int
	Run(int) *Run
	SetRun(int, *Run)
	SetModel(string)
	SetEffort(string)
	Metadata(project string, load bool) agent.SessionMetadata
	MergeMetadata(string, agent.SessionMetadata)
	ReserveExecutionEpoch(string, string) string
	ManagedStarted(int)
	ManagedResult(int, dg.State, string)
	NoteRuntime(model.Thread)
	RemoveThread(int, string)
}

type Adapter struct{ host Host }

func New(host Host) *Adapter { return &Adapter{host: host} }

var _ agent.Adapter = (*Adapter)(nil)

func (b *Adapter) ID() string                { return catalog.Antigravity }
func (b *Adapter) Name() string              { return catalog.For(b.ID()).Name }
func (b *Adapter) Icon() catalog.Icon        { return catalog.For(b.ID()).Icon }
func (b *Adapter) Ready() bool               { return b.host.State().Binary != "" }
func (b *Adapter) Problem() (string, bool)   { return b.host.State().Problem, true }
func (b *Adapter) Reconnect()                { b.Discover() }
func (b *Adapter) Settings() []agent.Setting { return nil }
func (b *Adapter) Model() string             { return b.host.State().Model }
func (b *Adapter) SetModel(v string)         { b.host.SetModel(v) }
func (b *Adapter) SetEffort(v string)        { b.host.SetEffort(v) }

func (b *Adapter) Discover() {
	if b.Ready() && b.host.State().Enabled {
		b.host.Metadata(b.host.Cwd(), true)
	}
}

func (b *Adapter) Commands(project string, load bool) agent.CommandCatalog {
	meta := b.host.Metadata(project, load)
	return agent.NativeCommands(meta.Commands, meta.Known, tr("Loading commands…"))
}

func (b *Adapter) ModelOptions() []agent.ModelOption {
	options := b.host.Metadata(b.host.Cwd(), true).Models
	if len(options) == 0 {
		return []agent.ModelOption{{Label: tr("Default model")}}
	}
	return options
}

func (b *Adapter) ModelChoices() []string {
	var out []string
	for _, option := range b.ModelOptions() {
		out = append(out, option.Value)
	}
	return out
}

func (b *Adapter) ModelLabel(id string) string {
	for _, option := range b.host.Metadata(b.host.Cwd(), false).Models {
		if option.Value == id {
			return option.Label
		}
	}
	if id == "" {
		return tr("Default model")
	}
	return id
}

func (b *Adapter) selectedModel(load bool) (agent.ModelOption, bool) {
	id := b.Model()
	for _, option := range b.host.Metadata(b.host.Cwd(), load).Models {
		if option.Value == id {
			return option, true
		}
	}
	return agent.ModelOption{}, false
}

func (b *Adapter) Caps() catalog.Capabilities {
	caps := catalog.For(b.ID()).Capabilities
	if option, ok := b.selectedModel(false); ok {
		caps.Effort = len(option.Efforts) > 1
	}
	return caps
}

func (b *Adapter) Effort() string {
	effort := b.host.State().Effort
	if option, ok := b.selectedModel(false); ok && len(option.Efforts) > 0 && !slices.Contains(option.Efforts, effort) {
		return ""
	}
	return effort
}

func (b *Adapter) EffortChoices() []string {
	if option, ok := b.selectedModel(true); ok && len(option.Efforts) > 0 {
		return option.Efforts
	}
	for _, option := range b.host.Metadata(b.host.Cwd(), true).Models {
		if option.Value == "" && len(option.Efforts) > 0 {
			return option.Efforts
		}
	}
	return []string{"", "low", "medium", "high"}
}

func modelOptions(s native.Session) []agent.ModelOption {
	model := s.Config("model")
	options := model.Values()
	if len(options) == 0 && len(s.Models.List) == 0 {
		return nil
	}
	effort := s.Config("thought_level")
	currentEfforts := []string{""}
	for _, option := range effort.Values() {
		if !slices.Contains(currentEfforts, option.Value) {
			currentEfforts = append(currentEfforts, option.Value)
		}
	}
	defaultEffort := ""
	if slices.Contains(currentEfforts, effort.CurrentValue) {
		defaultEffort = effort.CurrentValue
	}
	var out []agent.ModelOption
	add := func(id, label string, efforts []string, defaultEffort string) {
		if label == "" {
			label = id
		}
		out = append(out, agent.ModelOption{Value: id, Label: label, Efforts: efforts, DefaultEffort: defaultEffort})
	}
	add("", tr("Default model"), currentEfforts, defaultEffort)
	variants := make(map[string]bool, len(s.Models.List))
	for _, m := range s.Models.List {
		variants[m.ID] = true
		if len(options) == 0 {
			// The legacy model IDs already encode the thinking level.
			add(m.ID, m.Name, []string{""}, "")
		}
	}
	for _, option := range options {
		if option.Value == model.CurrentValue {
			add(option.Value, option.Name, currentEfforts, defaultEffort)
			continue
		}
		// ACP only exposes thought_level for the current model. The CLI's
		// legacy list also reports the variants offered for each other model.
		efforts := []string{""}
		for _, level := range []string{"low", "medium", "high", "xhigh", "max"} {
			if variants[option.Value+"-"+level] {
				efforts = append(efforts, level)
			}
		}
		add(option.Value, option.Name, efforts, "")
	}
	return out
}

func (*Adapter) CanRewind(model.Thread, model.Message) bool { return false }
func (*Adapter) Rewind(model.Thread, model.Message, string) {}
func (*Adapter) Steer(model.Thread, model.SendRequest) bool { return false }
func (b *Adapter) RunCommand(_ int, _, _ string) (int, string) {
	return 0, b.Name() + tr(" does not support this command.")
}

func (b *Adapter) Runtime(t model.Thread) tracker.SnapshotSource {
	caps := rt.Capabilities{Snapshot: true, SessionRoot: true, RequiresHost: true}
	run := b.host.Run(t.ID)
	if run == nil || run.client == nil {
		return tracker.SnapshotSource{Epoch: "disconnected", Caps: caps, Alive: func() bool { return false }}
	}
	client := run.client
	return tracker.SnapshotSource{Epoch: run.epoch, Caps: caps, Alive: client.Alive,
		Snapshot: func(context.Context) (tracker.TaskSnapshot, error) {
			return tracker.TaskSnapshot{Roots: []rt.Root{{PID: client.PID(), TaskID: "_session"}}}, nil
		}}
}

func (b *Adapter) Stop(t model.Thread) {
	run := b.host.Run(t.ID)
	if run == nil || run.stopping {
		return
	}
	run.stopping = true
	pending := b.takeApprovals(run)
	if !run.streaming {
		run.cancel()
		return
	}
	client, sessionID := run.client, run.sessionID
	// ACP cancellation is a notification. Escalate to stopping this process
	// group if the peer never finishes the turn.
	run.stopTimer = time.AfterFunc(5*time.Second, run.cancel)
	go func() {
		select {
		case <-run.promptWritten:
		case <-run.ctx.Done():
			return
		}
		if err := client.Notify("session/cancel", map[string]string{"sessionId": sessionID}); err != nil {
			run.cancel()
			return
		}
		for _, approval := range pending {
			if approval.form != nil {
				replyForm(client, approval.nativeID, map[string]any{"action": "cancel"})
			} else {
				replyPermission(client, approval.nativeID, approval.permission, "")
			}
		}
	}()
}

func (b *Adapter) Suspend(t model.Thread) {
	if run := b.host.Run(t.ID); run != nil {
		run.cancel()
		b.takeApprovals(run)
	}
}

func (b *Adapter) Archive(t model.Thread) {
	pid := textutil.FirstNonEmpty(t.ProfileID, b.host.State().ProfileID)
	if t.HistoryLoaded {
		if run := b.host.Run(t.ID); run != nil && !run.promptSent() {
			t.Messages = t.Messages[:min(run.firstMessage, len(t.Messages))]
		}
		messages := append([]model.Message(nil), t.Messages...)
		finishMessages(messages, "interrupted", time.Now().UnixMilli())
		if err := saveHistoryFor(pid, t.ServerID, messages); err != nil {
			b.host.SetStatus(err.Error())
			return
		}
	}
	if err := hideSessionFor(pid, t.ServerID, false); err != nil {
		b.host.SetStatus(err.Error())
		return
	}
	b.Suspend(t)
	b.host.RemoveThread(t.ID, t.ServerID)
}

func (b *Adapter) Delete(t model.Thread) {
	pid := textutil.FirstNonEmpty(t.ProfileID, b.host.State().ProfileID)
	if err := hideSessionFor(pid, t.ServerID, true); err != nil {
		b.host.SetStatus(err.Error())
		return
	}
	b.Suspend(t)
	b.host.RemoveThread(t.ID, t.ServerID)
}
