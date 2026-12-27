package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"

	agylogin "miya/internal/agent/antigravity/login"
	"miya/internal/agent/catalog"
	claudelogin "miya/internal/agent/claude/login"
	codexlogin "miya/internal/agent/codex/login"
	"miya/internal/agent/integrations"
	"miya/internal/agent/login"
	"miya/internal/agent/profile"
)

// AccountLoginTarget captures the target on the executor. Every native
// operation, including status, stays on that target even if the window moves.
func (c *Controller) AccountLoginTarget() func(login.Request) (login.State, error) {
	if cl := c.Remote; cl != nil {
		return func(r login.Request) (login.State, error) {
			var state login.State
			err := cl.Call("accountLogin", r, &state)
			if err != nil && strings.Contains(err.Error(), `unknown operation "accountLogin"`) {
				err = errors.New("Sign-in is not supported by this service. Update Miya on the target computer and reconnect.")
			}
			return state, err
		}
	}
	if c.logins == nil {
		ctx := c.Ctx
		if ctx == nil {
			ctx = context.Background()
		}
		c.logins = integrations.Logins(ctx)
	}
	integrations.SetLoginClient(c.logins, c.Client)
	m := c.logins
	return func(r login.Request) (login.State, error) {
		if pid := strings.TrimSpace(r.ProfileID); pid != "" {
			prov, err := c.loginProviderForProfile(r.Agent, pid)
			if err != nil {
				return login.State{}, err
			}
			m.SetProviderFor(r.Agent, pid, prov)
		}
		return m.Do(r)
	}
}

func (c *Controller) loginProviderForProfile(agentID, profileID string) (login.Provider, error) {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return nil, errors.New("profile id is required")
	}
	normAgent := catalog.Normalize(agentID)
	if normAgent == "" {
		normAgent = strings.ToLower(strings.TrimSpace(agentID))
	}
	p, ok := c.Profiles.Find(pid)
	if !ok {
		return nil, fmt.Errorf("profile %q not found", pid)
	}
	if normAgent != "" && p.Agent != normAgent {
		return nil, fmt.Errorf("profile %q belongs to agent %q, not %q", pid, p.Agent, normAgent)
	}
	if p.Archived {
		return nil, fmt.Errorf("profile %q is archived", pid)
	}
	if !p.Enabled {
		return nil, fmt.Errorf("profile %q is disabled", pid)
	}
	if p.AuthMode != profile.AuthNative {
		return nil, fmt.Errorf("profile %q uses a model provider and does not support native sign-in", pid)
	}
	switch p.Agent {
	case catalog.Claude:
		st := c.claudeSnapshotForProfile(p.ID)
		if st.Error != "" {
			return nil, errors.New(st.Error)
		}
		return claudelogin.Provider{Binary: st.Binary, Home: st.ConfigDir, Env: st.Env}, nil
	case catalog.Codex:
		bin, _, cfgDir, err := c.codexLaunchForProfile(p.ID)
		if err != nil {
			return nil, err
		}
		cl := c.codexClientForProfile(p.ID)
		if cl != nil {
			select {
			case <-cl.Done():
				cl = nil
			default:
			}
		}
		return codexlogin.Provider{Binary: bin, Home: cfgDir, Client: cl}, nil
	case catalog.Antigravity:
		st := c.antigravityStateForProfile(p.ID)
		if st.Problem != "" {
			return nil, errors.New(st.Problem)
		}
		return agylogin.Provider{Binary: st.Binary, Env: st.Env}, nil
	default:
		return nil, errors.New("This agent does not support native sign-in")
	}
}
