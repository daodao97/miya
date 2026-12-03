package desktopui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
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

var chromeSyncManager = sync.OnceValue(func() *chromecookiesync.Manager {
	return chromecookiesync.New(filepath.Join(appdir.Dir(), "chrome-cookie-sync.json"))
})
var chromeCookieListener net.Listener

func (app *App) restoreChromeCookieSync() {
	state := chromeSyncManager().State()
	if state.Minutes > 0 && !state.Disabled {
		app.chromeCookieSyncNote = app.ensureChromeCookieSync()
	}
}

func (app *App) ensureChromeCookieSync() string {
	if chromeCookieListener != nil {
		return ""
	}
	if appdir.Isolated() || chromecookiesync.RegisterHost() != nil {
		return tr("Could not register Miya with Chrome. Open the installed Mac app and try again.")
	}
	listener, err := chromecookiesync.Listen(chromecookiesync.Socket(), func(ctx context.Context, request chromecookiesync.Request) chromecookiesync.Response {
		result := chromeSyncManager().Handle(ctx, request, applyScheduledCookies)
		if request.Action != "check" {
			uiruntime.Invalidate()
		}
		return result
	})
	if err != nil {
		return tr("Could not start the local Chrome sync connection.")
	}
	chromeCookieListener = listener
	uiruntime.OnCleanup(func() {
		_ = listener.Close()
		chromeCookieListener = nil
	})
	return ""
}

func (app *App) setChromeCookieSync(disabled bool, minutes int) {
	if !disabled && minutes > 0 {
		if message := app.ensureChromeCookieSync(); message != "" {
			app.chromeCookieSyncNote = message
			return
		}
	}
	if err := chromeSyncManager().Configure(disabled, minutes); err != nil {
		app.chromeCookieSyncNote = tr("Could not save Chrome cookie settings.")
		return
	}
	app.chromeCookieSyncNote = ""
	uiruntime.Invalidate()
}

func (app *App) browserSettings(c *ui.Context) {
	state := chromeSyncManager().State()
	minutes := state.Minutes
	if minutes == 0 {
		minutes = chromecookiesync.DefaultMinutes
	}
	widgets.SettingsGroup(c, tr("Chrome cookies"), app.chromeCookieSyncNote,
		func() {
			title := tr("Enable Chrome cookie sync")
			widgets.SettingRow(c, title, "", func() {
				enabled := !state.Disabled && state.Minutes > 0
				if ui.Switch(c.Key("chrome-sync-enabled"), &enabled).Label(title).Disabled(state.Running).Changed() {
					app.setChromeCookieSync(!enabled, minutes)
				}
			})
		}, func() {
			title := tr("Scheduled sync")
			widgets.SettingRow(c, title, chromeSyncSummary(state), func() {
				labels := make([]string, len(chromecookiesync.Intervals))
				selected := 0
				for i, interval := range chromecookiesync.Intervals {
					labels[i] = fmt.Sprintf(tr("Every %d minutes"), interval)
					if interval == minutes {
						selected = i
					}
				}
				value := labels[selected]
				if ui.Select(c.Key("chrome-sync-interval"), &value, labels).Label(title).Disabled(state.Disabled || state.Minutes == 0 || state.Running).Changed() {
					for i, label := range labels {
						if value == label {
							app.setChromeCookieSync(false, chromecookiesync.Intervals[i])
							break
						}
					}
				}
			})
		}, func() {
			widgets.SettingRow(c, tr("Chrome profile"), tr("To use a different profile, disconnect this one and authorize the extension in the other profile."), func() {
				if widgets.SmallButton(c.Key("chrome-sync-disconnect"), tr("Disconnect"), state.Profile == "" || state.Running).Clicked() {
					if err := chromeSyncManager().Disconnect(); err != nil {
						app.chromeCookieSyncNote = tr("Could not save Chrome cookie settings.")
					} else {
						app.chromeCookieSyncNote = ""
					}
				}
			})
		},
	)
}

func chromeSyncSummary(state chromecookiesync.State) string {
	switch {
	case state.Disabled || state.Minutes == 0:
		return tr("Sync cookies from Chrome while Chrome and Miya are open.")
	case state.Profile == "":
		return tr("Open the Miya Cookie Sync extension in Chrome and authorize scheduled sync.")
	case state.Running:
		return tr("Syncing Chrome cookies…")
	case state.LastRun.IsZero():
		return tr("Waiting for Chrome to sync.")
	case state.Problem:
		return tr("The last Chrome cookie sync did not finish. Miya will retry.")
	default:
		return fmt.Sprintf(tr("Last sync at %s. %d cookies matched, %d skipped."), state.LastRun.Local().Format("15:04"), state.Report.Imported, state.Report.Skipped)
	}
}

func applyScheduledCookies(ctx context.Context, raw json.RawMessage) (chromecookiesync.Report, error) {
	uiruntime.Invalidate()
	var input []chromeCookie
	if err := json.Unmarshal(raw, &input); err != nil || input == nil {
		return chromecookiesync.Report{}, errors.New("invalid sync payload")
	}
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
	for _, entry := range input {
		if ctx.Err() != nil {
			return report, ctx.Err()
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
