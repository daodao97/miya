package workspaces

import (
	"context"
	"slices"
	"time"

	"miya/internal/remote"
	svcproto "miya/internal/service/protocol"
)

// AgentCatalog uses its own restricted connection, even when a workspace
// window is already connected to the same computer.
func AgentCatalog(ctx context.Context, link string) ([]svcproto.AgentOption, error) {
	cl, err := connectAgentProbe(ctx, link)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	stop := context.AfterFunc(ctx, cl.Close)
	defer stop()
	var options []svcproto.AgentOption
	err = cl.Call(svcproto.AgentCatalogOp, nil, &options)
	return options, err
}

// ComputerCheck contains only displayable capabilities. In particular it
// never holds connection errors, which can include private pairing details.
type ComputerCheck struct {
	AgentOnly   bool
	WorkspaceOK bool
	CatalogOK   bool
	NeedsUpdate bool
	Agents      []string
}

// CheckComputer performs a short desktop handshake, then checks the agent
// catalog independently. An older service can support just the former.
func CheckComputer(parent context.Context, link string) ComputerCheck {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	result := ComputerCheck{AgentOnly: remote.IsAgentOnlyLink(link)}
	if !result.AgentOnly {
		cl, err := handshake(ctx, link, "hello", true)
		switch {
		case err == nil:
			cl.Close()
			result.WorkspaceOK = true
		case err.Error() == svcproto.AgentOnlyMessage:
			// A bare address has no UI scope hint. Respect the host's grant.
			result.AgentOnly = true
		default:
			return ComputerCheck{NeedsUpdate: needsAgentUpdate(err)}
		}
	}
	if ctx.Err() != nil {
		return result
	}
	options, err := AgentCatalog(ctx, link)
	if err != nil {
		result.NeedsUpdate = needsAgentUpdate(err)
		return result
	}
	result.CatalogOK = true
	for _, o := range options {
		if o.Agent != "" && o.ProfileID != "" && !slices.Contains(result.Agents, o.Agent) {
			result.Agents = append(result.Agents, o.Agent)
		}
	}
	return result
}
