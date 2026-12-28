// Package pi integrates the pi coding agent. Each conversation has one pi
// process in RPC mode that lives across its turns; Miya keeps a copy of the
// conversation and the session file pi resumes from.
package pi

import (
	"context"
	"slices"
	"strings"

	"miya/internal/agent"
	agentmeta "miya/internal/agent/catalog"
	pinative "miya/internal/agent/pi/native"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	rt "miya/internal/runtime"
	"miya/internal/runtime/tracker"
	"miya/internal/textutil"
	"miya/locales"
)

func tr(s string) string { return locales.T(s) }

// State is what the workspace knows about pi.
type State struct {
	ProfileID, ConfigDir   string
	Binary, Error, Command string
	Args, Env              []string
	Model, Effort          string
	// Provider is the provider chosen for pi in Miya's settings, else the
	// endpoint of Miya's Claude Code settings; pi uses it when it is usable,
	// otherwise its own configuration.
	Provider pinative.Provider
	// MirroredProvider means a service window has the provider's model
	// catalog without the credentials needed to launch it.
	MirroredProvider bool
	// ClaudeModel is the model Claude Code runs by default.
	ClaudeModel string
}

type Host interface {
	agent.Workspace
	agent.Executions
	Snapshot() State
	Run(int) *pinative.Client
	SetRun(int, *pinative.Client)
	SetCommand(string)
	SetModel(string)
	SetEffort(string)
	ReserveExecutionEpoch(string, string) string
	NoteRuntime(model.Thread)
	ManagedStarted(int)
	ManagedResult(int, dg.State, string)
	Discover()
	RemoveThread(int, string)
	// Commands are pi's own slash commands in project, and whether they
	// are known yet; load starts reading them when they are not fresh.
	Commands(project string, load bool) ([]model.ComposerChoice, bool)
}

type Adapter struct{ host Host }

func New(host Host) *Adapter { return &Adapter{host: host} }

var _ agent.Adapter = (*Adapter)(nil)

func (b Adapter) ID() string                   { return agentmeta.Pi }
func (b Adapter) Name() string                 { return model.AgentName(agentmeta.Pi) }
func (b Adapter) Icon() agentmeta.Icon         { return agentmeta.For(agentmeta.Pi).Icon }
func (b Adapter) Caps() agentmeta.Capabilities { return agentmeta.For(agentmeta.Pi).Capabilities }
func (b Adapter) Discover()                    { b.host.Discover() }
func (b Adapter) Ready() bool                  { return b.host.Snapshot().Binary != "" }
func (b Adapter) Problem() (string, bool)      { return b.host.Snapshot().Error, false }
func (b Adapter) Reconnect()                   {}
func (b Adapter) Open(t model.Thread)          { b.LoadHistory(t) }

// Stop aborts the running turn; the process stays for the next one.
func (b Adapter) Stop(t model.Thread) {
	if run := b.host.Run(t.ID); run != nil {
		b.dismissDialogs(run, true)
		go func() {
			if run.Abort() != nil {
				run.Stop()
			}
		}()
	}
}

func (b Adapter) stopProcess(t model.Thread) {
	if run := b.host.Run(t.ID); run != nil {
		b.dismissDialogs(run, true)
		b.host.SetRun(t.ID, nil)
		go run.Stop()
	}
}

// Archive and delete forget Miya's entry; pi keeps its session file.
// The session is hidden from discovery, which would otherwise list it again.
func (b Adapter) Archive(t model.Thread) {
	b.stopProcess(t)
	pid := t.ProfileID
	if pid == "" {
		pid = b.host.Snapshot().ProfileID
	}
	pinative.HideSessionFor(pid, t.ServerID)
	b.host.RemoveThread(t.ID, t.ServerID)
}

func (b Adapter) Delete(t model.Thread) {
	b.Archive(t)
	pid := t.ProfileID
	if pid == "" {
		pid = b.host.Snapshot().ProfileID
	}
	pinative.RemoveRecordFor(pid, t.ServerID)
}

func (b Adapter) Suspend(t model.Thread) {
	b.stopProcess(t)
	t.Busy = false
	pid := t.ProfileID
	if pid == "" {
		pid = b.host.Snapshot().ProfileID
	}
	pinative.SaveRecordFor(pid, t, "")
}

func (b Adapter) Settings() []agent.Setting {
	c := b.host
	return []agent.Setting{{
		ID:          "pi-command",
		Title:       tr("Pi launch command"),
		Help:        tr("Leave blank to use pi. Arguments and environment variables are supported. Pi uses the Anthropic provider of the Claude Code launch command when it sets ANTHROPIC_BASE_URL and a token, otherwise its own configuration. Pi runs tools without asking for approval."),
		Placeholder: "pi",
		Value:       func() string { return c.Snapshot().Command },
		Save:        func(v string) { c.SetCommand(v) },
		Status: func() (string, bool) {
			s := c.Snapshot()
			if s.Error != "" {
				return s.Error, true
			}
			parts := append(append(append([]string(nil), s.Env...), s.Binary), s.Args...)
			line := "→ " + strings.Join(parts, " ")
			if s.Provider.Usable() {
				line += "\n" + tr("Provider: ") + s.Provider.BaseURL + " (" + tr("from Claude Code settings") + ")"
			} else {
				line += "\n" + tr("Provider: pi's own configuration")
			}
			return line, false
		},
	}}
}

// Commands are Miya's own and those of pi's extensions, prompt templates
// and skills. Pi runs any other slash command it is sent, so they go to it
// as typed.
func (b Adapter) Commands(project string, load bool) agent.CommandCatalog {
	choices, known := b.host.Commands(project, load)
	return agent.NativeCommands(choices, known, tr("Loading pi commands…"))
}

// CommandChoices are the composer's entries for pi's commands.
func CommandChoices(list []pinative.Command) []model.ComposerChoice {
	out := make([]model.ComposerChoice, 0, len(list))
	for _, cmd := range list {
		if cmd.Name == "" {
			continue
		}
		detail := strings.TrimSpace(cmd.Description)
		if r := []rune(detail); len(r) > 140 {
			detail = string(r[:140]) + "…"
		}
		out = append(out, model.ComposerChoice{Name: cmd.Name, Detail: detail})
	}
	return out
}

// ReadCommands starts pi as s runs it in cwd to list its commands.
func ReadCommands(ctx context.Context, s State, cwd string) ([]model.ComposerChoice, error) {
	opts := pinative.Options{Binary: s.Binary, Args: s.Args, Env: s.Env, Cwd: cwd}
	list, err := pinative.Commands(ctx, opts)
	return CommandChoices(list), err
}

func (b Adapter) RunCommand(_ int, command, _ string) (int, string) {
	if command == "fast" || command == "fast on" || command == "fast off" {
		return 0, tr("/fast is only supported by Codex.")
	}
	return 0, b.Name() + tr(" does not support this command.")
}

// Steer adds a message to the running turn; pi delivers it before its next
// model call.
func (b Adapter) Steer(t model.Thread, req model.SendRequest) bool {
	run := b.host.Run(t.ID)
	if run == nil || !run.Streaming() {
		return false
	}
	req.Steer = true
	b.Send(req)
	return true
}

func (b Adapter) Runtime(t model.Thread) tracker.SnapshotSource {
	caps := rt.Capabilities{Snapshot: true, SessionRoot: true, RequiresHost: true}
	run := b.host.Run(t.ID)
	if run == nil {
		return tracker.SnapshotSource{Epoch: "disconnected", Caps: caps, Alive: func() bool { return false }}
	}
	return tracker.SnapshotSource{Epoch: run.Epoch(), Caps: caps, Alive: run.Alive, Snapshot: func(context.Context) (tracker.TaskSnapshot, error) {
		return tracker.TaskSnapshot{Known: true, Tasks: []rt.Task{}, Roots: []rt.Root{{PID: run.PID(), TaskID: "_session"}}}, nil
	}}
}

// Models are those of the Claude provider, which Miya registers with pi.
// Without it pi chooses from its own configuration.
var piModels = []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-1"}

var piEfforts = []string{"", "off", "minimal", "low", "medium", "high", "xhigh"}

func providerModels(s State) []string {
	if len(s.Provider.Models) > 0 {
		return append([]string(nil), s.Provider.Models...)
	}
	out := append([]string(nil), piModels...)
	for _, m := range []string{s.Provider.Model, s.ClaudeModel} {
		if m != "" && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

func (s State) hasProviderModels() bool {
	return s.MirroredProvider || s.Provider.Usable()
}

// defaultModel is what a turn runs when no model is chosen.
func defaultModel(s State) string {
	if !s.hasProviderModels() {
		return ""
	}
	if len(s.Provider.Models) > 0 {
		return textutil.FirstNonEmpty(s.Provider.Model, s.Provider.Models[0])
	}
	return textutil.FirstNonEmpty(s.Provider.Model, s.ClaudeModel, piModels[1])
}

// servedModel is v when pi can run it: any model without Miya's provider,
// else one the provider serves. A choice kept from another provider, such
// as a Claude model after switching to a configured one, is "", the
// provider's default, since pi would reject it as not found.
func servedModel(s State, v string) string {
	if v == "" || !s.hasProviderModels() || slices.Contains(providerModels(s), v) {
		return v
	}
	return ""
}

// ServedModel applies the same provider check to a conversation override
// as to the profile selection and the model sent to pi.
func (b Adapter) ServedModel(v string) string {
	return servedModel(b.host.Snapshot(), v)
}

// TurnModel resolves a provider default even for an ephemeral process
// with no previous session or selected model.
func (s State) TurnModel(requested string) string {
	return firstOf(servedModel(s, requested), defaultModel(s))
}

func (b Adapter) ModelChoices() []string {
	s := b.host.Snapshot()
	out := []string{""}
	if s.hasProviderModels() {
		return append(out, providerModels(s)...)
	}
	if s.Model != "" {
		out = append(out, s.Model)
	}
	return out
}

func (b Adapter) ModelLabel(v string) string {
	if v != "" {
		return v
	}
	if m := defaultModel(b.host.Snapshot()); m != "" {
		return tr("Default · ") + m
	}
	return tr("Default model")
}

func (b Adapter) EffortChoices() []string { return piEfforts }
func (b Adapter) Model() string {
	s := b.host.Snapshot()
	return servedModel(s, s.Model)
}
func (b Adapter) Effort() string     { return b.host.Snapshot().Effort }
func (b Adapter) SetModel(v string)  { b.host.SetModel(v) }
func (b Adapter) SetEffort(v string) { b.host.SetEffort(v) }

func (b Adapter) ModelOptions() []agent.ModelOption {
	defaultID := defaultModel(b.host.Snapshot())
	var out []agent.ModelOption
	for _, v := range b.ModelChoices() {
		out = append(out, agent.ModelOption{Value: v, Label: textutil.FirstNonEmpty(v, defaultID), Efforts: append([]string(nil), piEfforts...)})
	}
	return out
}

// Print asks pi once, as its conversations run it with the state s: its
// provider, and model, or the conversations' default when "". See
// pinative.Print.
func Print(ctx context.Context, s State, cwd, model, system, prompt string) (string, error) {
	opts := pinative.Options{Binary: s.Binary, Args: s.Args, Env: s.Env, Cwd: cwd, Provider: s.Provider, Models: providerModels(s)}
	model = textutil.FirstNonEmpty(servedModel(s, model), servedModel(s, s.Model), defaultModel(s))
	opts.Model = model
	if s.Provider.Usable() {
		ext, err := pinative.EnsureExtension()
		if err != nil {
			return "", err
		}
		opts.Extension = ext
	}
	return pinative.Print(ctx, opts, system, prompt)
}
