package controller

import (
	"context"
	"errors"
	"slices"
	"strings"

	"miya/internal/agent"
	"miya/internal/agent/catalog"
	"miya/internal/agent/cli"
	"miya/internal/agent/paired"
	"miya/internal/async"
	svcproto "miya/internal/service/protocol"
)

// pairedCatalog runs on the agent computer's executor. Never serialize a
// profile, an agent snapshot, or the service's regular window state here.
func (c *Controller) pairedCatalog() []svcproto.AgentOption {
	var out []svcproto.AgentOption
	views := c.ProfileViews()
	for _, id := range []string{catalog.Codex, catalog.Claude, catalog.Pi} {
		if !c.agentAvailable(id) {
			continue
		}
		add := func(profileID, name string) {
			b, err := c.BackendForProfile(profileID)
			if err != nil || b.ID() != id || (id != catalog.Codex && !b.Ready()) {
				return
			}
			out = append(out, svcproto.AgentOption{Agent: id, ProfileID: profileID, ProfileName: name, Model: b.Model(), Effort: b.Effort(), Models: b.ModelOptions(), Efforts: b.EffortChoices()})
		}
		if len(views) == 0 {
			add(c.DefaultProfileID(id), "")
			continue
		}
		for _, v := range views {
			if v.Agent == id && v.Enabled && !v.Archived && v.Usable {
				name := v.Name
				if v.Legacy {
					name = ""
				}
				add(v.ID, name)
			}
		}
	}
	return out
}

func (c *Controller) preparePairedTurn(ctx context.Context, turn svcproto.AgentTurn, stream svcproto.AgentStream) (async.Reply, error) {
	if ctx == nil || stream == nil || ctx.Err() != nil || len(turn.Input) > 2<<20 || strings.TrimSpace(turn.Input) == "" {
		return nil, errors.New(tr("Invalid paired agent turn"))
	}
	options := c.pairedCatalog()
	idx := slices.IndexFunc(options, func(o svcproto.AgentOption) bool { return o.Agent == turn.Agent && o.ProfileID == turn.ProfileID })
	if idx < 0 {
		return nil, errors.New(tr("This agent or profile is no longer available on the paired computer"))
	}
	option := options[idx]
	mi := slices.IndexFunc(option.Models, func(m agent.ModelOption) bool { return m.Value == turn.Model })
	if turn.Model != "" && mi < 0 && turn.Model != option.Model {
		return nil, errors.New(tr("This model is unavailable on the paired computer"))
	}
	efforts := option.Efforts
	if mi >= 0 && len(option.Models[mi].Efforts) > 0 {
		efforts = option.Models[mi].Efforts
	}
	if turn.Effort != "" && !slices.Contains(efforts, turn.Effort) && !(turn.Model == option.Model && turn.Effort == option.Effort) {
		return nil, errors.New(tr("This model does not offer the selected reasoning effort"))
	}
	var launch paired.Launch
	switch turn.Agent {
	case catalog.Codex:
		binary, cmd, _, err := c.codexLaunchForProfile(turn.ProfileID)
		if err != nil {
			return nil, errors.New(tr("Could not load the paired Codex profile"))
		}
		launch.Config = cli.Config{Binary: binary, Args: cmd.Args, Env: cmd.Env}
	case catalog.Claude:
		cmd := c.claudeSnapshotForProfile(turn.ProfileID)
		launch.Config = cli.Config{Binary: cmd.Binary, Args: cmd.Args, Env: cmd.Env}
	case catalog.Pi:
		cmd := c.piSnapshotForProfile(turn.ProfileID)
		turn.Model = cmd.TurnModel(turn.Model)
		launch.Config = cli.Config{Binary: cmd.Binary, Args: cmd.Args, Env: cmd.Env}
		launch.PiProvider = cmd.Provider
		for _, m := range option.Models {
			if m.Value != "" {
				launch.PiModels = append(launch.PiModels, m.Value)
			}
		}
	default:
		return nil, errors.New(tr("This agent does not support paired projects"))
	}
	service := c.parentContext()
	c.pairedWorkers.Add(1)
	return func() (any, error) {
		defer c.pairedWorkers.Add(-1)
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(service, cancel)
		defer stop()
		return nil, paired.Run(ctx, launch, turn, stream)
	}, nil
}
