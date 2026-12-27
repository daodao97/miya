package quota

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"miya/internal/agent/catalog"
)

type Provider interface {
	ID() string
	Read(context.Context) (Reading, error)
}

type accountProvider interface {
	ReadWithAccount(context.Context) (Reading, error)
}

type ProfileProvider interface {
	Provider
	ReadProfile(context.Context, Target, bool) (Reading, error)
}

type Resetter interface {
	Provider
	Reset(context.Context, ResetAttempt) (ResetResult, error)
}

type ProfileResetter interface {
	Resetter
	ResetProfile(context.Context, Target, ResetAttempt) (ResetResult, error)
}

// Service routes subscription operations without knowing provider protocols.
// Construct it with the integrations supported by the executable.
type Service struct{ providers []Provider }

func NewService(providers ...Provider) *Service {
	return &Service{providers: append([]Provider(nil), providers...)}
}

// ReadAll returns usage in catalog order. Excluded agent IDs and disabled
// opt-in agents keep their slots without invoking a provider.
func (s *Service) ReadAll(ctx context.Context, enabledAgents []string, excludedAgents ...string) []Reading {
	return s.readAll(ctx, false, enabledAgents, excludedAgents)
}

// ReadSubscriptions includes account details for the desktop subscription cards.
func (s *Service) ReadSubscriptions(ctx context.Context, enabledAgents []string) []Reading {
	return s.readAll(ctx, true, enabledAgents, nil)
}

// ReadTargets reads quota for the supplied profile targets in catalog order,
// grouping multiple profiles of the same agent consecutively. When targets is
// empty it falls back to the legacy one-account-per-agent read.
func (s *Service) ReadTargets(ctx context.Context, targets []Target, includeAccount bool, enabledAgents []string, excludedAgents ...string) []Reading {
	if len(targets) == 0 {
		return s.readAll(ctx, includeAccount, enabledAgents, excludedAgents)
	}
	providers := catalog.Usage()
	type slot struct {
		read    bool
		usageID string
		target  Target
	}
	var slots []slot
	for _, d := range providers {
		if slices.Contains(excludedAgents, d.ID) || d.OptIn && !slices.Contains(enabledAgents, d.ID) {
			slots = append(slots, slot{usageID: d.UsageID})
			continue
		}
		matched := false
		for _, target := range targets {
			norm := catalog.Normalize(target.Agent)
			if norm == d.ID || target.Agent == d.UsageID {
				matched = true
				slots = append(slots, slot{read: true, usageID: d.UsageID, target: target})
			}
		}
		if !matched {
			slots = append(slots, slot{usageID: d.UsageID})
		}
	}
	readings := make([]Reading, len(slots))
	var wg sync.WaitGroup
	for i, item := range slots {
		if !item.read {
			readings[i] = Reading{Agent: item.usageID}
			continue
		}
		wg.Go(func() {
			readings[i] = s.ReadProfile(ctx, item.target, includeAccount)
		})
	}
	wg.Wait()
	return readings
}

// ReadProfile reads quota for one profile target.
func (s *Service) ReadProfile(ctx context.Context, target Target, includeAccount bool) Reading {
	usageID := target.Agent
	if d := catalog.For(target.Agent); d.UsageID != "" {
		usageID = d.UsageID
	}
	r := Reading{Agent: usageID, ProfileID: target.ProfileID, ProfileName: target.ProfileName, At: time.Now()}
	for _, p := range s.providers {
		if p.ID() != usageID {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var err error
		if pp, ok := p.(ProfileProvider); ok {
			r, err = pp.ReadProfile(ctx, target, includeAccount)
		} else {
			read := p.Read
			if provider, ok := p.(accountProvider); includeAccount && ok {
				read = provider.ReadWithAccount
			}
			r, err = read(ctx)
		}
		if ctx.Err() != nil {
			err = errors.New("Read timed out. Try again later.")
		}
		r.Agent, r.At = usageID, time.Now()
		if r.ProfileID == "" {
			r.ProfileID = target.ProfileID
		}
		if r.ProfileName == "" {
			r.ProfileName = target.ProfileName
		}
		if err != nil {
			r.Error, r.Windows = err.Error(), nil
		}
		return r
	}
	r.Error = "Unsupported agent"
	return r
}

func (s *Service) readAll(ctx context.Context, includeAccount bool, enabledAgents, excludedAgents []string) []Reading {
	providers := catalog.Usage()
	readings := make([]Reading, len(providers))
	var wg sync.WaitGroup
	for i, d := range providers {
		if slices.Contains(excludedAgents, d.ID) || d.OptIn && !slices.Contains(enabledAgents, d.ID) {
			readings[i] = Reading{Agent: d.UsageID}
			continue
		}
		wg.Go(func() { readings[i] = s.read(ctx, d.UsageID, includeAccount) })
	}
	wg.Wait()
	return readings
}

func (s *Service) Read(ctx context.Context, id string) Reading {
	return s.read(ctx, id, false)
}

func (s *Service) read(ctx context.Context, id string, includeAccount bool) Reading {
	r := Reading{Agent: id, At: time.Now()}
	for _, p := range s.providers {
		if p.ID() != id {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var err error
		read := p.Read
		if provider, ok := p.(accountProvider); includeAccount && ok {
			read = provider.ReadWithAccount
		}
		r, err = read(ctx)
		if ctx.Err() != nil {
			err = errors.New("Read timed out. Try again later.")
		}
		r.Agent, r.At = id, time.Now()
		if err != nil {
			r.Error, r.Windows = err.Error(), nil
		}
		return r
	}
	r.Error = "Unsupported agent"
	return r
}

func (s *Service) Reset(ctx context.Context, attempt ResetAttempt) (ResetResult, error) {
	var candidates []Resetter
	for _, p := range s.providers {
		if reset, ok := p.(Resetter); ok && (attempt.Agent == "" || attempt.Agent == p.ID()) {
			candidates = append(candidates, reset)
		}
	}
	// Older desktop clients omitted Agent because only one integration could
	// reset quota. Keep that request valid only when its owner is unambiguous.
	if len(candidates) != 1 {
		return ResetResult{}, errors.New("Confirmed reset provider missing or unsupported")
	}
	return candidates[0].Reset(ctx, attempt)
}

// ResetProfile routes a confirmed reset attempt to a specific profile target.
func (s *Service) ResetProfile(ctx context.Context, target Target, attempt ResetAttempt) (ResetResult, error) {
	usageID := attempt.Agent
	if usageID == "" {
		if d := catalog.For(target.Agent); d.UsageID != "" {
			usageID = d.UsageID
		} else {
			usageID = target.Agent
		}
	}
	var candidates []Resetter
	for _, p := range s.providers {
		if reset, ok := p.(Resetter); ok && (usageID == "" || usageID == p.ID()) {
			candidates = append(candidates, reset)
		}
	}
	if len(candidates) != 1 {
		return ResetResult{}, errors.New("Confirmed reset provider missing or unsupported")
	}
	if pr, ok := candidates[0].(ProfileResetter); ok && (target.Home != "" || target.Binary != "" || target.ProfileID != "") {
		return pr.ResetProfile(ctx, target, attempt)
	}
	return candidates[0].Reset(ctx, attempt)
}
