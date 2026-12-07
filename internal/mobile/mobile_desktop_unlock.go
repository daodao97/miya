package mobile

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/biometrics"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"miya/internal/desktop/control"
	phonecache "miya/internal/phone/cache"
	"miya/internal/widgets"
)

// Only the Keychain holds a saved password. The page retains flags and its
// desktop-specific key; an automatic attempt runs once per observed lock cycle.
type DesktopUnlockState struct {
	revision                                          uint64
	Locked, Busy, Saved, checked, attempted, Remember bool
	Key, Text, Status                                 string
}

func DesktopUnlockKey(id string) string {
	if id == "" {
		return ""
	}
	return "desktop-unlock-v1-" + id
}

func (p *MobileDesktopPage) canUnlock() bool { return !p.WindowOnly || p.Pickable }

func (m *App) DesktopCheckSavedUnlock(p *MobileDesktopPage) {
	if !p.canUnlock() || p.Unlock.checked || p.Unlock.Key == "" || m.Store == nil {
		return
	}
	p.Unlock.checked = true
	store, key, revision := m.Store, p.Unlock.Key, p.Unlock.revision
	m.desktopDo(p, func(ctx context.Context) func() {
		data, err := store.Get(key)
		saved := err == nil && len(data) > 0
		clear(data)
		return func() {
			if p.Unlock.revision != revision {
				return
			}
			p.Unlock.Saved = saved
			if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) && !p.Unlock.Busy {
				p.Unlock.Status = tr("Unable to read the saved password. Unlock manually.")
			}
			m.desktopAutoUnlock(p)
		}
	})
}

func (m *App) DesktopLockChanged(p *MobileDesktopPage, locked bool) {
	if !p.canUnlock() || p.Unlock.Busy {
		return
	}
	wasLocked := p.Unlock.Locked
	p.Unlock.Locked = locked
	if !locked {
		if wasLocked {
			p.Unlock.Status = ""
		}
		p.Unlock.Text, p.Unlock.attempted = "", false
		if p.pendingLaunchApp != nil && p.Active {
			app := *p.pendingLaunchApp
			p.pendingLaunchApp = nil
			m.desktopLaunchApp(p, app)
		}
		return
	}
	// Old queued clicks and text must not interleave with unlocking.
	p.Queue, p.text, p.Image = nil, "", nil
	m.desktopAutoUnlock(p)
}

func (m *App) desktopAutoUnlock(p *MobileDesktopPage) {
	if p.Active && p.canUnlock() && p.Unlock.Locked && p.Unlock.Saved && !p.Unlock.attempted && !p.Unlock.Busy {
		m.desktopBeginUnlock(p, true)
	}
}

func (m *App) DesktopUnlock(p *MobileDesktopPage) {
	m.desktopBeginUnlock(p, false)
}

func (m *App) desktopBeginUnlock(p *MobileDesktopPage, saved bool) {
	if !p.Active || !p.canUnlock() || !p.Unlock.Locked || p.Unlock.Busy || (!saved && !control.ValidUnlockPassword(p.Unlock.Text)) {
		return
	}
	password, remember := p.Unlock.Text, p.Unlock.Remember
	store, key := m.Store, p.Unlock.Key
	p.Unlock.Text, p.Unlock.Busy, p.Unlock.attempted = "", true, true
	p.Unlock.Status = tr("Unlocking Mac…")
	if saved || remember {
		p.Unlock.Status = tr("Verify your identity to use your Mac login password…")
	}
	m.desktopDo(p, func(ctx context.Context) func() {
		result := m.DesktopPerformUnlock(ctx, p.Client, store, key, password, saved, remember)
		password = ""
		return func() {
			p.Unlock.Busy = false
			if result.SavedChanged {
				p.Unlock.revision++
				p.Unlock.Saved = result.Saved
			}
			switch status := control.Status(result.Err); {
			case result.Err == nil, status == 409:
				p.Unlock.Locked, p.Unlock.Status = false, ""
				if p.pendingLaunchApp != nil && p.Active {
					app := *p.pendingLaunchApp
					p.pendingLaunchApp = nil
					m.desktopLaunchApp(p, app)
				}
			case status == 410:
				m.DesktopFinish(p, result.Err.Error())
			case status == 401:
				p.Unlock.Status = tr("The password did not unlock your Mac. Check it and retry manually.")
			default:
				p.Unlock.Status = result.Err.Error()
			}
			if result.StorageError {
				p.Unlock.Status = tr("Keychain operation failed. Password storage is unchanged.")
			}
		}
	})
}

type desktopUnlockResult struct {
	Err                               error
	SavedChanged, Saved, StorageError bool
}

func (m *App) authenticateDesktopUnlock(ctx context.Context) error {
	if m.DesktopAuthenticate != nil {
		return m.DesktopAuthenticate(ctx)
	}
	return biometrics.Authenticate(ctx, tr("Verify your identity to save or use your Mac login password"))
}

// Keep native failure details out of the UI, but distinguish packaging errors,
// device setup, and cancellation so the person can take the right next step.
func desktopUnlockAuthenticationError(err error) error {
	message := "Identity verification incomplete. Unlock manually or retry the saved password."
	switch {
	case errors.Is(err, mygo.ErrUnsupported), errors.Is(err, biometrics.ErrMissingPurpose):
		message = "Identity verification is unavailable in this app build. Update Miya, or disable password saving to unlock manually."
	case errors.Is(err, context.DeadlineExceeded):
		message = "Identity verification timed out. Try again."
	case errors.Is(err, biometrics.ErrPasscodeNotSet):
		message = "Set a device passcode in system settings to save or use your Mac password."
	case errors.Is(err, biometrics.ErrInactive), errors.Is(err, biometrics.ErrBusy):
		message = "Return to Miya and close any system dialog, then retry identity verification."
	case errors.Is(err, biometrics.ErrFailed):
		message = "Identity verification failed. Try biometrics or your device passcode again."
	case errors.Is(err, biometrics.ErrUnavailable), errors.Is(err, biometrics.ErrNotEnrolled), errors.Is(err, biometrics.ErrLockedOut):
		message = "Device authentication is unavailable. Check biometrics and your device passcode in system settings, or unlock manually without saving."
	}
	return errors.New(tr(message))
}

// Called off the UI thread. Fresh device authentication gates every saved
// password use and every opt-in save. Only a confirmed successful unlock is
// saved. Cancellation never submits the password or creates a new saved item.
func (m *App) DesktopPerformUnlock(ctx context.Context, client *control.Client, store phonecache.SecretStore, key, password string, saved, remember bool) (result desktopUnlockResult) {
	defer func() { password = "" }()
	if saved || remember {
		if store == nil || key == "" {
			result.Err = errors.New(tr("Keychain unavailable. Disable password saving and unlock manually."))
			return
		}
		authCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		err := m.authenticateDesktopUnlock(authCtx)
		cancel()
		if err != nil {
			result.Err = desktopUnlockAuthenticationError(err)
			return
		}
	}
	if err := ctx.Err(); err != nil {
		result.Err = err
		return
	}
	if saved {
		data, err := store.Get(key)
		if err != nil || !control.ValidUnlockPassword(string(data)) {
			clear(data)
			result.Err = errors.New(tr("Unable to read the saved password. Enter it manually."))
			return
		}
		password = string(data)
		clear(data)
	}
	requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result.Err = client.Unlock(requestCtx, password)
	if result.Err == nil && remember && !saved {
		// Serialize writes with forgetting a password and removing a pairing.
		m.DesktopWrites.Mu.Lock()
		if ctx.Err() == nil {
			data := []byte(password)
			err := store.Set(key, data)
			clear(data)
			result.SavedChanged, result.Saved, result.StorageError = err == nil, err == nil, err != nil
		}
		m.DesktopWrites.Mu.Unlock()
	}
	if saved && control.Status(result.Err) == 401 {
		m.DesktopWrites.Mu.Lock()
		err := store.Delete(key)
		m.DesktopWrites.Mu.Unlock()
		result.SavedChanged, result.StorageError = err == nil, err != nil
	}
	return
}

func (m *App) DesktopForgetUnlock(p *MobileDesktopPage) {
	if p.Unlock.Busy || m.Store == nil || p.Unlock.Key == "" {
		return
	}
	p.Unlock.Busy = true
	p.Unlock.revision++
	store, key := m.Store, p.Unlock.Key
	m.desktopDo(p, func(ctx context.Context) func() {
		m.DesktopWrites.Mu.Lock()
		err := store.Delete(key)
		m.DesktopWrites.Mu.Unlock()
		return func() {
			p.Unlock.Busy = false
			if err != nil {
				p.Unlock.Status = tr("Unable to delete the saved password. Try again.")
				return
			}
			p.Unlock.Saved, p.Unlock.Remember, p.Unlock.Text = false, false, ""
			p.Unlock.Status = tr("Saved login password removed for this Mac")
		}
	})
}

func (m *App) desktopUnlockView(p *MobileDesktopPage) {
	if !p.canUnlock() || (!p.Unlock.Locked && p.Unlock.Status == "") {
		return
	}
	pal := m.Pal
	// Unlocked, only a short status line remains; the saved password lives
	// in the toolbar so it never takes a row of its own.
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !p.Unlock.Locked {
		// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
		ui.Text(p.Unlock.Status).Key("desktop-unlock-status").Style(s.FontSize(m.Font(12)), s.TextColor(pal.muted), s.MaxLines(2)).
			ContentTransition(ui.ContentTransition{}).Style(widgets.CrossFade)
		return
	}
	// The card rises in as the Mac locks, and fades once it is unlocked.
	// TODO(mygo 1.0): .Background(pal.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(pal.sep) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("desktop-unlock").Style(s.Width(s.Fill), s.Padding(14), s.Gap(10), s.Background(pal.surface), s.BorderWidth(0.5), s.BorderColor(pal.sep), s.Radius(mobileRadiusCard)).Style(widgets.Reveal).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.Unlock.Locked {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				widgets.Icon("lock", 18, pal.ink)
				// TODO(mygo 1.0): .FontSize(m.Font(15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tr("Mac is locked")).Style(s.FontSize(m.Font(15)), s.FontWeight(600))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.Unlock.Text in a *ui.Signal and pass it
				// TODO(mygo 1.0): .Background(m.groupedSurface()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(pal.line) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(…), s.BorderColor(…), or the style s.Dynamic(func() s.Attr {…})
				field := ui.TextInput(widgets.ValueSignal(&p.Unlock.Text)).Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnGo)
				field.Key("desktop-unlock-text").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(44), s.Padding(10, 14), s.Background(m.groupedSurface()), s.BorderWidth(0.5), s.BorderColor(pal.line), s.Radius(mobileRadiusControl))

				field.Password(true).Placeholder(tr("Enter Mac login password")).Label(tr("Mac login password")).Disabled(p.Unlock.Busy)
				canUnlock := !p.Unlock.Busy && control.ValidUnlockPassword(p.Unlock.Text)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				{
					onActivate := func() {
						if canUnlock {
							m.DesktopUnlock(p)
						}
					}
					m.ApprovalButton("desktop-unlock", tr("Unlock"), true, !canUnlock).OnClick(onActivate)
					field.OnSubmit(onActivate)
				}
			})
			if p.Unlock.Saved {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					m.ApprovalButton("desktop-unlock-saved", tr("Verify and unlock"), false, p.Unlock.Busy).Style(s.Grow(1), s.MinWidth(0)).OnClick(func() {
						defer m.Refresh()
						m.desktopBeginUnlock(p, true)
					})
					// TODO(mygo 1.0): phoneButton no longer takes a context: give the key to the element it makes with .Key
					forget := m.phoneButton().Style(s.Padding(0, 10, 0, 10), s.Justify(s.Center)).Label(tr("Forget password")).Disabled(p.Unlock.Busy)
					forgetColor := pal.danger
					if p.Unlock.Busy {
						forgetColor = pal.muted
					}
					forget.Children(func() {
						// TODO(mygo 1.0): .FontSize(m.Font(14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(forgetColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(tr("Forget password")).Style(s.FontSize(m.Font(14)), s.FontWeight(500), s.TextColor(forgetColor))
					})
					forget.OnClick(func() {
						defer m.Refresh()
						m.DesktopForgetUnlock(p)
					})
				})
			}
			if m.Store != nil && p.Unlock.Key != "" {
				ui.Row().Key("desktop-unlock-save-row").Style(s.Width(s.Fill), s.MinHeight(44), s.Gap(12), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .FontSize(m.Font(13)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(tr("Save password for automatic unlock after identity verification")).Style(s.FontSize(m.Font(13)), s.TextColor(pal.muted), s.Grow(1), s.MinWidth(0))
					// TODO(mygo 1.0): PhoneSwitch no longer takes a context: give the key to the element it makes with .Key
					m.PhoneSwitch(&p.Unlock.Remember, tr("Save password for automatic unlock after identity verification")).Disabled(p.Unlock.Busy)
				})
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.Unlock.Status != "" {
			// TODO(mygo 1.0): .FontSize(m.Font(12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(pal.muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(p.Unlock.Status).Key("status").Style(s.FontSize(m.Font(12)), s.TextColor(pal.muted), s.MaxLines(3)).
				ContentTransition(ui.ContentTransition{}).Style(widgets.Reveal)
		}
	})
}
