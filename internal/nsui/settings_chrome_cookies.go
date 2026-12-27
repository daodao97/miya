package nsui

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"miya/internal/appdir"
	"miya/internal/chromecookiesync"
	"miya/internal/uiruntime"
)

var errInvalidChromeCookie = errors.New("invalid Chrome cookie")

var chromeSyncManager = sync.OnceValue(func() *chromecookiesync.Manager {
	return chromecookiesync.New(filepath.Join(appdir.Dir(), "chrome-cookie-sync.json"))
})

var chromeCookieReader = sync.OnceValue(func() *chromecookiesync.Reader {
	return chromecookiesync.NewReader("")
})

var (
	chromeSchedulerMu   sync.Mutex
	chromeSchedulerStop func()
	chromeCookieScope   *core.Scope
)

func setChromeCookieScope(cx *core.Scope) {
	chromeSchedulerMu.Lock()
	chromeCookieScope = cx
	chromeSchedulerMu.Unlock()
}

func currentChromeCookieScope() *core.Scope {
	chromeSchedulerMu.Lock()
	defer chromeSchedulerMu.Unlock()
	return chromeCookieScope
}

func validChromeCookieHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	ascii, err := idna.Lookup.ToASCII(host)
	return err == nil && ascii == host && host != "" && !strings.HasSuffix(host, ".")
}

func invalidChromeCookieChar(c rune) bool { return c < 0x20 || c == 0x7f || c == ';' }

func validChromeCookieText(text string) bool {
	return strings.TrimSpace(text) == text && !strings.ContainsFunc(text, invalidChromeCookieChar)
}

func chromeToWebCookie(raw chromecookiesync.Cookie) (core.WebCookie, error) {
	domain := strings.TrimPrefix(raw.Domain, ".")
	if strings.HasPrefix(domain, "[") && strings.HasSuffix(domain, "]") {
		domain = domain[1 : len(domain)-1]
	}
	if !validChromeCookieHost(domain) {
		return core.WebCookie{}, errInvalidChromeCookie
	}
	if !raw.HostOnly {
		suffix, _ := publicsuffix.PublicSuffix(domain)
		if _, err := netip.ParseAddr(domain); err == nil || suffix == domain {
			return core.WebCookie{}, errInvalidChromeCookie
		}
		domain = "." + domain
	}
	p := raw.Path
	if !strings.HasPrefix(p, "/") || strings.ContainsFunc(p, invalidChromeCookieChar) ||
		raw.Name == "" || strings.Contains(raw.Name, "=") ||
		!validChromeCookieText(raw.Name) || !validChromeCookieText(raw.Value) {
		return core.WebCookie{}, errInvalidChromeCookie
	}
	var sameSite core.WebSameSite
	switch raw.SameSite {
	case "lax", "unspecified", "":
		sameSite = core.WebSameSiteLax
	case "strict":
		sameSite = core.WebSameSiteStrict
	case "no_restriction":
		sameSite = core.WebSameSiteNone
	default:
		return core.WebCookie{}, errInvalidChromeCookie
	}
	lowerName := strings.ToLower(raw.Name)
	if (!raw.Secure && (sameSite == core.WebSameSiteNone || strings.HasPrefix(lowerName, "__secure-") || strings.HasPrefix(lowerName, "__host-"))) ||
		(strings.HasPrefix(lowerName, "__host-") && (!raw.HostOnly || p != "/")) {
		return core.WebCookie{}, errInvalidChromeCookie
	}
	cookie := core.WebCookie{
		Name:     raw.Name,
		Value:    raw.Value,
		Domain:   domain,
		Path:     p,
		Secure:   raw.Secure,
		HTTPOnly: raw.HTTPOnly,
		SameSite: sameSite,
	}
	if raw.ExpirationDate != nil {
		seconds := *raw.ExpirationDate
		if seconds < 0 || seconds >= 253402300800 {
			return core.WebCookie{}, errInvalidChromeCookie
		}
		cookie.Expires = time.Unix(int64(seconds), 0).UTC()
	}
	return cookie, nil
}

type webCookieKey struct{ name, domain, path string }

func sameWebCookie(a, b core.WebCookie) bool {
	return a.Value == b.Value && a.Domain == b.Domain && a.Path == b.Path && a.Name == b.Name &&
		a.Expires.Equal(b.Expires) && a.Secure == b.Secure && a.HTTPOnly == b.HTTPOnly && a.SameSite == b.SameSite
}

func listWebCookiesSync(ctx context.Context, cx *core.Scope) ([]core.WebCookie, error) {
	type res struct {
		cookies []core.WebCookie
		err     error
	}
	ch := make(chan res, 1)
	cx.Post(func() {
		cx.WebCookies(core.WebCookieFilter{}, func(cookies []core.WebCookie, err error) {
			ch <- res{cookies: cookies, err: err}
		})
	})
	select {
	case out := <-ch:
		return out.cookies, out.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func setWebCookiesSync(ctx context.Context, cx *core.Scope, cookies []core.WebCookie) error {
	ch := make(chan error, 1)
	cx.Post(func() {
		cx.SetWebCookies(cookies, func(err error) { ch <- err })
	})
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func applyDirectChromeCookies(ctx context.Context, input []chromecookiesync.Cookie) (chromecookiesync.Report, error) {
	uiruntime.Invalidate()
	cx := currentChromeCookieScope()
	if cx == nil {
		return chromecookiesync.Report{}, errors.New("browser cookie store unavailable")
	}
	existing, err := listWebCookiesSync(ctx, cx)
	if err != nil {
		return chromecookiesync.Report{}, err
	}
	current := make(map[webCookieKey]core.WebCookie, len(existing))
	for _, c := range existing {
		current[webCookieKey{c.Name, c.Domain, c.Path}] = c
	}
	wanted := make(map[webCookieKey]core.WebCookie, len(input))
	var toSet []core.WebCookie
	var report chromecookiesync.Report
	now := time.Now()
	for _, raw := range input {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		cookie, err := chromeToWebCookie(raw)
		if err != nil || (!cookie.Expires.IsZero() && !cookie.Expires.After(now)) {
			report.Skipped++
			continue
		}
		key := webCookieKey{cookie.Name, cookie.Domain, cookie.Path}
		if old, ok := current[key]; !ok || !sameWebCookie(old, cookie) {
			toSet = append(toSet, cookie)
		}
		wanted[key] = cookie
	}
	if len(toSet) > 0 {
		if err := setWebCookiesSync(ctx, cx, toSet); err != nil {
			return report, err
		}
	}
	if len(wanted) == 0 {
		return report, nil
	}
	stored, err := listWebCookiesSync(ctx, cx)
	if err != nil {
		return report, err
	}
	for _, c := range stored {
		key := webCookieKey{c.Name, c.Domain, c.Path}
		if expected, ok := wanted[key]; ok && sameWebCookie(c, expected) {
			report.Imported++
			delete(wanted, key)
		}
	}
	report.Skipped += len(wanted)
	return report, nil
}

func ensureChromeCookieScheduler(cx *core.Scope) {
	if cx != nil {
		setChromeCookieScope(cx)
	}
	chromeSchedulerMu.Lock()
	defer chromeSchedulerMu.Unlock()
	if chromeSchedulerStop != nil {
		return
	}
	chromeSchedulerStop = chromeSyncManager().Start(
		chromeCookieReader().ReadProfile,
		applyDirectChromeCookies,
		func() { uiruntime.Invalidate() },
	)
}

func restoreChromeCookieSync(cx *core.Scope) {
	setChromeCookieScope(cx)
	if runtime.GOOS != "darwin" {
		return
	}
	state := chromeSyncManager().State()
	if state.Minutes > 0 && !state.Disabled {
		ensureChromeCookieScheduler(cx)
	}
	cx.Cleanup(func() {
		chromeSchedulerMu.Lock()
		stop := chromeSchedulerStop
		chromeSchedulerStop = nil
		chromeCookieScope = nil
		chromeSchedulerMu.Unlock()
		if stop != nil {
			stop()
		}
	})
}

func discoverChromeProfiles() ([]chromecookiesync.Profile, string) {
	dir, err := chromecookiesync.DefaultChromeDir()
	if err != nil {
		return nil, ""
	}
	profiles, lastUsed, err := chromecookiesync.DiscoverProfiles(dir)
	if err != nil {
		return nil, ""
	}
	return profiles, chromecookiesync.PickDefaultProfile(profiles, lastUsed)
}

func chromeCookieSettingsGroup(cx *core.Scope) ui.SettingsGroup {
	profiles := core.NewSignalFunc[[]chromecookiesync.Profile](cx, nil, nil)
	defaultProfile := core.NewSignal(cx, "")
	note := core.NewSignal(cx, "")
	loaded := core.NewSignal(cx, false)
	refresh := func() {
		list, def := discoverChromeProfiles()
		profiles.Set(list)
		defaultProfile.Set(def)
		loaded.Set(true)
	}
	cx.Post(refresh)

	resolveProfile := func(saved string) string {
		for _, p := range profiles.GetUntracked() {
			if p.Dir == saved {
				return saved
			}
		}
		return defaultProfile.GetUntracked()
	}
	configure := func(disabled bool, minutes int, profile string) {
		if err := chromeSyncManager().Configure(disabled, minutes, profile); err != nil {
			note.Set(tr("Could not save Chrome cookie settings."))
			return
		}
		note.Set("")
		if !disabled && minutes > 0 {
			ensureChromeCookieScheduler(cx)
		}
		uiruntime.Invalidate()
	}
	syncNow := func(profile string) {
		if profile == "" {
			return
		}
		st := chromeSyncManager().State()
		minutes := st.Minutes
		if minutes == 0 {
			minutes = chromecookiesync.DefaultMinutes
		}
		if st.Profile != profile {
			if err := chromeSyncManager().Configure(st.Disabled, minutes, profile); err != nil {
				note.Set(tr("Could not save Chrome cookie settings."))
				return
			}
		}
		note.Set("")
		ensureChromeCookieScheduler(cx)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			_, _ = chromeSyncManager().SyncNow(ctx, chromeCookieReader().ReadProfile, applyDirectChromeCookies)
		}()
	}

	return ui.SettingsGroup{
		ID:    "chrome-cookies",
		Title: tr("Chrome cookies"),
		Items: []ui.SettingsItem{{
			ID: "chrome-cookies-body",
			Content: core.Dynamic(func(cx *core.Scope) core.Node {
				_ = loaded.Get()
				list := profiles.Get()
				state := Live(func() chromecookiesync.State { return chromeSyncManager().State() })()
				minutes := state.Minutes
				if minutes == 0 {
					minutes = chromecookiesync.DefaultMinutes
				}
				activeProfile := resolveProfile(state.Profile)
				hasProfiles := len(list) > 0
				enabled := !state.Disabled && state.Minutes > 0

				var profileControl core.Node
				profileHelp := tr("Choose which local Chrome profile to import cookies from.")
				if !hasProfiles {
					profileHelp = tr("No local Chrome profiles with cookies were found on this Mac.")
					profileControl = settingsButton("chrome-sync-refresh", tr("Refresh"), refresh, func() bool { return state.Running })
				} else {
					opts := make([]ui.Option[string], len(list))
					for i, p := range list {
						opts[i] = ui.Option[string]{Value: p.Dir, Label: p.Label}
					}
					profileControl = settingsSelect{
						TestID:   "chrome-sync-profile",
						Label:    tr("Chrome profile"),
						Options:  opts,
						Value:    func() string { return activeProfile },
						Disabled: func() bool { return state.Running },
						OnChange: func(next string) { configure(state.Disabled, minutes, next) },
					}
				}

				intervalOpts := make([]ui.Option[int], len(chromecookiesync.Intervals))
				for i, interval := range chromecookiesync.Intervals {
					intervalOpts[i] = ui.Option[int]{Value: interval, Label: fmt.Sprintf(tr("Every %d minutes"), interval)}
				}

				return settingsColumn(
					settingsText(cx, note.Get),
					ui.FormSection{Children: []core.Node{
						ui.FormRow{
							Title:  tr("Enable Chrome cookie sync"),
							Detail: tr("Import cookies directly from Chrome on this Mac without installing an extension. On first sync, macOS prompts for Keychain access to Chrome Safe Storage."),
							Control: settingsToggle("chrome-sync-enabled", tr("Enable Chrome cookie sync"), func() bool { return enabled }, func(on bool) {
								configure(!on, minutes, activeProfile)
							}, func() bool { return state.Running || (!enabled && !hasProfiles) }),
						},
						ui.FormRow{
							Title:   tr("Chrome profile"),
							Detail:  profileHelp,
							Control: profileControl,
						},
						ui.FormRow{
							Title:  tr("Scheduled sync"),
							Detail: chromeSyncSummary(state, hasProfiles),
							Control: settingsActions(
								ui.Select[int]{
									TestID:   "chrome-sync-interval",
									Label:    tr("Scheduled sync"),
									Options:  intervalOpts,
									Value:    func() int { return minutes },
									Disabled: func() bool { return !enabled || state.Running },
									OnChange: func(next int) { configure(false, next, activeProfile) },
								},
								settingsButton("chrome-sync-now", tr("Sync now"), func() { syncNow(activeProfile) }, func() bool {
									return state.Running || activeProfile == ""
								}),
							),
						},
					}},
				)
			}),
		}},
	}
}

func chromeSyncSummary(state chromecookiesync.State, hasProfiles bool) string {
	switch {
	case state.Running:
		return tr("Syncing Chrome cookies…")
	case !hasProfiles:
		return tr("No local Chrome profiles with cookies were found on this Mac.")
	case state.AuthDenied:
		return tr("Keychain access for Chrome Safe Storage was denied. Allow access and click Sync now to retry.")
	case state.Problem:
		return tr("The last Chrome cookie sync did not finish. Miya will retry.")
	case !state.LastRun.IsZero():
		return fmt.Sprintf(tr("Last sync at %s. %d cookies matched, %d skipped."), state.LastRun.Local().Format("15:04"), state.Report.Imported, state.Report.Skipped)
	case state.Disabled || state.Minutes == 0:
		return tr("Read cookies directly from Chrome on this Mac without an extension.")
	default:
		return tr("Waiting for the next Chrome cookie sync.")
	}
}
