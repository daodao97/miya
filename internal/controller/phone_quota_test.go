package controller

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"miya/internal/agent/account"
	"miya/internal/agent/catalog"
	"miya/internal/agent/profile"
	"miya/internal/agent/quota"
	phoneproto "miya/internal/phone/protocol"
	"miya/locales"
)

type phoneQuotaProvider struct {
	id    string
	calls atomic.Int32
	read  func(context.Context) (quota.Reading, error)
}

func (p *phoneQuotaProvider) ID() string { return p.id }
func (p *phoneQuotaProvider) Read(ctx context.Context) (quota.Reading, error) {
	p.calls.Add(1)
	return p.read(ctx)
}

func runPhoneQuotaDispatch(t *testing.T, dispatch <-chan func()) {
	t.Helper()
	select {
	case f := <-dispatch:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for controller dispatch")
	}
}

func TestPhoneQuotaRefreshAndMerge(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	previous := locales.Current()
	t.Cleanup(func() { locales.SetCurrent(previous) })
	locales.SetCurrent("zh-Hans")

	codex := &phoneQuotaProvider{id: catalog.For(catalog.Codex).UsageID}
	claude := &phoneQuotaProvider{id: catalog.For(catalog.Claude).UsageID, read: func(context.Context) (quota.Reading, error) {
		return quota.Reading{Windows: []quota.Window{{Name: "5 hours", Used: 17}}}, nil
	}}
	agy := &phoneQuotaProvider{id: catalog.For(catalog.Antigravity).UsageID, read: func(context.Context) (quota.Reading, error) {
		return quota.Reading{Windows: []quota.Window{
			{Name: "Gemini · 5 hours", Used: 0, ResetsAt: 100},
			{Name: "Gemini · 7 days", Used: 72, ResetsAt: 200},
		}}, nil
	}}
	dispatch := make(chan func(), 8)
	c := &Controller{Run: func(f func()) { dispatch <- f }}
	c.phoneQuota.service = quota.NewService(agy, claude, codex)
	c.QuotaLimits.RateLimits = &account.QuotaSnapshot{Primary: &account.QuotaWindow{UsedPercent: 30}}
	assertAgents := func(want ...string) {
		t.Helper()
		var got []string
		for _, q := range c.PhoneQuotas() {
			got = append(got, q.Agent)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("quota agents = %v, want %v", got, want)
		}
	}

	c.refreshPhoneQuotas(time.Now())
	if c.phoneQuota.cancel != nil {
		t.Fatal("read started without a phone")
	}
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	c.watchPhoneQuotas(ctx)
	runPhoneQuotaDispatch(t, dispatch)
	assertAgents(catalog.Codex, catalog.Claude)
	if got := claude.calls.Load(); got != 1 || codex.calls.Load() != 0 || agy.calls.Load() != 0 {
		t.Fatalf("unexpected first read counts: Claude=%d Codex=%d Antigravity=%d", got, codex.calls.Load(), agy.calls.Load())
	}
	if got := c.PhoneQuotas()[1].Windows[0].Label; got != "5 小时" {
		t.Fatalf("Claude label = %q", got)
	}
	c.refreshPhoneQuotas(c.phoneQuota.next.Add(-time.Second))
	if c.phoneQuota.cancel != nil {
		t.Fatal("read started before its refresh interval")
	}

	c.SetAgentEnabled(catalog.Antigravity, true)
	c.refreshPhoneQuotas(time.Now())
	runPhoneQuotaDispatch(t, dispatch)
	assertAgents(catalog.Codex, catalog.Claude, catalog.Antigravity)
	wantAgy := []phoneproto.QuotaWindow{
		{Label: "Gemini · 5 小时", UsedPercent: 0, ResetsAt: 100},
		{Label: "Gemini · 7 天", UsedPercent: 72, ResetsAt: 200},
	}
	if got := c.PhoneQuotas()[2].Windows; !reflect.DeepEqual(got, wantAgy) {
		t.Fatalf("Antigravity windows = %+v", got)
	}

	agy.read = func(context.Context) (quota.Reading, error) {
		return quota.Reading{}, errors.New("temporary failure")
	}
	claude.read = func(context.Context) (quota.Reading, error) { return quota.Reading{}, nil }
	c.refreshPhoneQuotas(c.phoneQuota.next)
	runPhoneQuotaDispatch(t, dispatch)
	assertAgents(catalog.Codex, catalog.Antigravity)
	if got := c.PhoneQuotas()[1].Windows; !reflect.DeepEqual(got, wantAgy) {
		t.Fatalf("failed read replaced cached Antigravity windows: %+v", got)
	}

	c.SetAgentEnabled(catalog.Antigravity, false)
	assertAgents(catalog.Codex)
	c.refreshPhoneQuotas(time.Now())
	runPhoneQuotaDispatch(t, dispatch)
	if agy.calls.Load() != 2 || claude.calls.Load() != 4 {
		t.Fatalf("unexpected read counts after disabling: Antigravity=%d Claude=%d", agy.calls.Load(), claude.calls.Load())
	}
	c.SetAgentEnabled(catalog.Antigravity, true)
	assertAgents(catalog.Codex)
}

func TestPhoneQuotaRefreshSharedUntilLastDisconnect(t *testing.T) {
	started := make(chan context.Context, 2)
	claude := &phoneQuotaProvider{id: catalog.For(catalog.Claude).UsageID, read: func(ctx context.Context) (quota.Reading, error) {
		started <- ctx
		<-ctx.Done()
		return quota.Reading{}, ctx.Err()
	}}
	dispatch := make(chan func(), 8)
	c := &Controller{Run: func(f func()) { dispatch <- f }}
	c.phoneQuota.service = quota.NewService(claude)
	dial := func() context.CancelFunc {
		ctx, stop := context.WithCancel(context.Background())
		t.Cleanup(stop)
		c.watchPhoneQuotas(ctx)
		return stop
	}
	waitForRead := func() context.Context {
		select {
		case ctx := <-started:
			return ctx
		case <-time.After(5 * time.Second):
			t.Fatal("connecting phone did not start quota read")
			return nil
		}
	}

	first, second := dial(), dial()
	readCtx := waitForRead()
	c.refreshPhoneQuotas(c.phoneQuota.next)
	first()
	runPhoneQuotaDispatch(t, dispatch)
	if readCtx.Err() != nil || c.phoneQuota.connections != 1 || claude.calls.Load() != 1 {
		t.Fatal("phone sessions did not share one running refresh")
	}
	second()
	runPhoneQuotaDispatch(t, dispatch)
	if readCtx.Err() == nil || c.phoneQuota.connections != 0 {
		t.Fatal("last disconnect did not cancel the quota read")
	}
	reconnect := dial()
	readCtx = waitForRead()
	runPhoneQuotaDispatch(t, dispatch) // The canceled read's late completion.
	if readCtx.Err() != nil || c.phoneQuota.cancel == nil {
		t.Fatal("old read interfered with reconnect's refresh")
	}
	reconnect()
	runPhoneQuotaDispatch(t, dispatch)
	runPhoneQuotaDispatch(t, dispatch)
	c.refreshPhoneQuotas(time.Now().Add(phoneQuotaInterval))
	if c.phoneQuota.cancel != nil || claude.calls.Load() != 2 {
		t.Fatal("quota reads resumed with no phone connected")
	}
}

type phoneProfileQuotaProvider struct {
	id          string
	readProfile func(context.Context, quota.Target, bool) (quota.Reading, error)
}

func (p *phoneProfileQuotaProvider) ID() string { return p.id }
func (p *phoneProfileQuotaProvider) Read(context.Context) (quota.Reading, error) {
	return quota.Reading{Agent: p.id}, nil
}
func (p *phoneProfileQuotaProvider) ReadProfile(ctx context.Context, target quota.Target, includeAccount bool) (quota.Reading, error) {
	return p.readProfile(ctx, target, includeAccount)
}

func TestPhoneQuotasGroupsMultipleCodexProfilesUnderOneAgent(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	previous := locales.Current()
	t.Cleanup(func() { locales.SetCurrent(previous) })
	locales.SetCurrent("en")

	var polled []string
	codexProv := &phoneProfileQuotaProvider{
		id: catalog.For(catalog.Codex).UsageID,
		readProfile: func(_ context.Context, target quota.Target, _ bool) (quota.Reading, error) {
			polled = append(polled, target.ProfileID)
			return quota.Reading{
				Agent:       "codex",
				ProfileID:   target.ProfileID,
				ProfileName: target.ProfileName,
				Account:     "secret-dev1@example.com",
				AccountKey:  "id:secret-acct",
				Plan:        "pro",
				Windows:     []quota.Window{{Name: "5 hours", Used: 42, ResetsAt: 200}},
			}, nil
		},
	}

	short := 300
	dispatch := make(chan func(), 8)
	c := &Controller{
		Run: func(f func()) { dispatch <- f },
		Profiles: profile.Config{
			Version:  profile.CurrentVersion,
			Defaults: map[string]string{catalog.Codex: "codex-default"},
			Profiles: []profile.Profile{
				{ID: "codex-default", Name: "Codex", Agent: catalog.Codex, Enabled: true, Legacy: true, AuthMode: profile.AuthNative},
				{ID: "codex-dev1", Name: "dev1", Agent: catalog.Codex, Enabled: true, AuthMode: profile.AuthNative},
			},
		},
		QuotaLimits: account.Limits{
			RateLimits: &account.QuotaSnapshot{
				Primary: &account.QuotaWindow{WindowDurationMins: &short, UsedPercent: 17},
			},
		},
	}
	c.phoneQuota.service = quota.NewService(codexProv)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	c.watchPhoneQuotas(ctx)
	runPhoneQuotaDispatch(t, dispatch)

	if !slices.Equal(polled, []string{"codex-dev1"}) {
		t.Fatalf("expected only non-live secondary Codex profile to be polled, got %v", polled)
	}
	quotas := c.PhoneQuotas()
	if len(quotas) != 1 || quotas[0].Agent != catalog.Codex {
		t.Fatalf("expected one grouped Codex AgentQuota entry, got %+v", quotas)
	}
	if len(quotas[0].Profiles) != 2 {
		t.Fatalf("expected 2 grouped Codex profiles, got %+v", quotas[0].Profiles)
	}
	if quotas[0].Profiles[0].ProfileID != "codex-default" || quotas[0].Profiles[0].Windows[0].UsedPercent != 17 {
		t.Fatalf("primary Codex profile mismatch: %+v", quotas[0].Profiles[0])
	}
	if quotas[0].Profiles[1].ProfileID != "codex-dev1" || quotas[0].Profiles[1].ProfileName != "dev1" || quotas[0].Profiles[1].Plan != "pro" || quotas[0].Profiles[1].Windows[0].UsedPercent != 42 {
		t.Fatalf("secondary Codex profile mismatch: %+v", quotas[0].Profiles[1])
	}
}
