package desktopui

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"miya/internal/appdir"
	"miya/internal/chromecookiesync"
	"miya/internal/uiruntime"
	"miya/internal/widgets"
)

type chromeProfileOption struct {
	Dir   string
	Label string
}

var chromeSyncManager = sync.OnceValue(func() *chromecookiesync.Manager {
	return chromecookiesync.New(filepath.Join(appdir.Dir(), "chrome-cookie-sync.json"))
})

var chromeCookieReader = sync.OnceValue(func() *chromecookiesync.Reader {
	return chromecookiesync.NewReader("")
})

var (
	chromeSchedulerMu   sync.Mutex
	chromeSchedulerStop func()
)

func (app *App) refreshChromeProfiles() {
	app.chromeProfilesLoaded = true
	dir, err := chromecookiesync.DefaultChromeDir()
	if err != nil {
		app.chromeProfiles = nil
		app.chromeDefaultProfile = ""
		return
	}
	profiles, lastUsed, err := chromecookiesync.DiscoverProfiles(dir)
	if err != nil {
		app.chromeProfiles = nil
		app.chromeDefaultProfile = ""
		return
	}
	options := make([]chromeProfileOption, len(profiles))
	for i, p := range profiles {
		options[i] = chromeProfileOption{Dir: p.Dir, Label: p.Label}
	}
	app.chromeProfiles = options
	app.chromeDefaultProfile = chromecookiesync.PickDefaultProfile(profiles, lastUsed)
}

func (app *App) hasChromeProfile(dir string) bool {
	for _, p := range app.chromeProfiles {
		if p.Dir == dir {
			return true
		}
	}
	return false
}

func (app *App) resolveChromeProfile(saved string) string {
	if saved != "" && app.hasChromeProfile(saved) {
		return saved
	}
	return app.chromeDefaultProfile
}

func (app *App) ensureChromeCookieScheduler() {
	chromeSchedulerMu.Lock()
	defer chromeSchedulerMu.Unlock()
	if chromeSchedulerStop != nil {
		return
	}
	stop := chromeSyncManager().Start(
		chromeCookieReader().ReadProfile,
		applyDirectCookies,
		func() { uiruntime.Invalidate() },
	)
	chromeSchedulerStop = stop
	uiruntime.OnCleanup(func() {
		chromeSchedulerMu.Lock()
		fn := chromeSchedulerStop
		chromeSchedulerStop = nil
		chromeSchedulerMu.Unlock()
		if fn != nil {
			fn()
		}
	})
}

func (app *App) restoreChromeCookieSync() {
	app.refreshChromeProfiles()
	state := chromeSyncManager().State()
	if state.Minutes > 0 && !state.Disabled {
		if !app.hasChromeProfile(state.Profile) && app.chromeDefaultProfile != "" {
			_ = chromeSyncManager().Configure(false, state.Minutes, app.chromeDefaultProfile)
		}
		app.ensureChromeCookieScheduler()
	}
}

func (app *App) setChromeCookieSync(disabled bool, minutes int, profile string) {
	if err := chromeSyncManager().Configure(disabled, minutes, profile); err != nil {
		app.chromeCookieSyncNote = tr("Could not save Chrome cookie settings.")
		return
	}
	app.chromeCookieSyncNote = ""
	if !disabled && minutes > 0 {
		app.ensureChromeCookieScheduler()
	}
	uiruntime.Invalidate()
}

func (app *App) syncChromeCookiesNow(profile string) {
	if profile == "" {
		return
	}
	state := chromeSyncManager().State()
	minutes := state.Minutes
	if minutes == 0 {
		minutes = chromecookiesync.DefaultMinutes
	}
	if state.Profile != profile {
		if err := chromeSyncManager().Configure(state.Disabled, minutes, profile); err != nil {
			app.chromeCookieSyncNote = tr("Could not save Chrome cookie settings.")
			return
		}
	}
	app.chromeCookieSyncNote = ""
	app.ensureChromeCookieScheduler()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = chromeSyncManager().SyncNow(ctx, chromeCookieReader().ReadProfile, applyDirectCookies)
	}()
}

func (app *App) browserSettings(c *ui.Context) {
	if !app.chromeProfilesLoaded {
		app.refreshChromeProfiles()
	}
	state := chromeSyncManager().State()
	minutes := state.Minutes
	if minutes == 0 {
		minutes = chromecookiesync.DefaultMinutes
	}
	activeProfile := app.resolveChromeProfile(state.Profile)
	hasProfiles := len(app.chromeProfiles) > 0
	enabled := !state.Disabled && state.Minutes > 0

	widgets.SettingsGroup(c, tr("Chrome cookies"), app.chromeCookieSyncNote,
		func() {
			title := tr("Enable Chrome cookie sync")
			help := tr("Import cookies directly from Chrome on this Mac without installing an extension. On first sync, macOS prompts for Keychain access to Chrome Safe Storage.")
			widgets.SettingRow(c, title, help, func() {
				on := enabled
				if ui.Switch(c.Key("chrome-sync-enabled"), &on).Label(title).Disabled(state.Running || (!on && !hasProfiles)).Changed() {
					app.setChromeCookieSync(!on, minutes, activeProfile)
				}
			})
		}, func() {
			title := tr("Chrome profile")
			help := tr("Choose which local Chrome profile to import cookies from.")
			if !hasProfiles {
				help = tr("No local Chrome profiles with cookies were found on this Mac.")
			}
			widgets.SettingRow(c, title, help, func() {
				if !hasProfiles {
					if widgets.SmallButton(c.Key("chrome-sync-refresh"), tr("Refresh"), state.Running).Clicked() {
						app.refreshChromeProfiles()
						uiruntime.Invalidate()
					}
					return
				}
				labels := make([]string, len(app.chromeProfiles))
				selected := 0
				for i, p := range app.chromeProfiles {
					labels[i] = p.Label
					if p.Dir == activeProfile {
						selected = i
					}
				}
				value := labels[selected]
				if ui.Select(c.Key("chrome-sync-profile"), &value, labels).Label(title).Disabled(state.Running).Changed() {
					for i, label := range labels {
						if value == label {
							app.setChromeCookieSync(state.Disabled, minutes, app.chromeProfiles[i].Dir)
							break
						}
					}
				}
			})
		}, func() {
			title := tr("Scheduled sync")
			widgets.SettingRow(c, title, chromeSyncSummary(state, hasProfiles), func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					labels := make([]string, len(chromecookiesync.Intervals))
					selected := 0
					for i, interval := range chromecookiesync.Intervals {
						labels[i] = fmt.Sprintf(tr("Every %d minutes"), interval)
						if interval == minutes {
							selected = i
						}
					}
					value := labels[selected]
					if ui.Select(c.Key("chrome-sync-interval"), &value, labels).Label(title).Disabled(!enabled || state.Running).Changed() {
						for i, label := range labels {
							if value == label {
								app.setChromeCookieSync(false, chromecookiesync.Intervals[i], activeProfile)
								break
							}
						}
					}
					if widgets.SmallButton(c.Key("chrome-sync-now"), tr("Sync now"), state.Running || activeProfile == "").Clicked() {
						app.syncChromeCookiesNow(activeProfile)
					}
				})
			})
		},
	)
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

func applyDirectCookies(ctx context.Context, input []chromecookiesync.Cookie) (chromecookiesync.Report, error) {
	uiruntime.Invalidate()
	cookies, err := mygo.Cookies.List(mygo.CookieFilter{})
	if err != nil {
		return chromecookiesync.Report{}, err
	}
	current := make(map[cookieKey]mygo.Cookie, len(cookies))
	for _, cookie := range cookies {
		current[keyOfCookie(cookie)] = cookie
	}
	wanted := make(map[cookieKey]mygo.Cookie, len(input))
	var report chromecookiesync.Report
	for _, raw := range input {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		val := raw.Value
		hostOnly := raw.HostOnly
		entry := chromeCookie{
			Name:           raw.Name,
			Value:          &val,
			Domain:         raw.Domain,
			Path:           raw.Path,
			HostOnly:       &hostOnly,
			Secure:         raw.Secure,
			HTTPOnly:       raw.HTTPOnly,
			SameSite:       raw.SameSite,
			ExpirationDate: raw.ExpirationDate,
		}
		cookie, err := entry.asCookie()
		if err != nil || (!cookie.Expires.IsZero() && !cookie.Expires.After(time.Now())) {
			report.Skipped++
			continue
		}
		key := keyOfCookie(cookie)
		if old, ok := current[key]; !ok || !sameChromeCookie(old, cookie) {
			if mygo.Cookies.Set(cookie) != nil {
				report.Skipped++
				continue
			}
		}
		wanted[key] = cookie
	}
	if len(wanted) == 0 {
		return report, nil
	}
	stored, err := mygo.Cookies.List(mygo.CookieFilter{})
	if err != nil {
		return report, err
	}
	for _, cookie := range stored {
		key := keyOfCookie(cookie)
		if expected, ok := wanted[key]; ok && sameChromeCookie(cookie, expected) {
			report.Imported++
			delete(wanted, key)
		}
	}
	report.Skipped += len(wanted)

	return report, nil
}

func sameChromeCookie(a, b mygo.Cookie) bool {
	return a.Value == b.Value && a.Domain == b.Domain && a.Path == b.Path && a.Name == b.Name &&
		a.Expires.Equal(b.Expires) && a.Secure == b.Secure && a.HTTPOnly == b.HTTPOnly && a.SameSite == b.SameSite
}
