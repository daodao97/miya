package chromecookiesync

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"miya/internal/fsutil"
)

const DefaultMinutes = 15

var Intervals = []int{5, DefaultMinutes, 30, 60}

type Settings struct {
	Disabled bool   `json:"disabled,omitempty"`
	Minutes  int    `json:"minutes,omitempty"`
	Profile  string `json:"profile,omitempty"`
}

type Report struct {
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
}

type State struct {
	Settings
	Running    bool
	LastRun    time.Time
	Report     Report
	Problem    bool
	AuthDenied bool
}

type ReadFunc func(ctx context.Context, profileDir string) ([]Cookie, int, error)
type ApplyFunc func(ctx context.Context, cookies []Cookie) (Report, error)

// Reader reads and decrypts cookies from a local Chrome profile without an extension.
type Reader struct {
	chromeDir    string
	readPassword func() ([]byte, error)
	readDB       func(dbPath string) (int, []RawCookie, error)

	mu  sync.Mutex
	key []byte
}

func NewReader(chromeDir string) *Reader {
	return &Reader{
		chromeDir:    chromeDir,
		readPassword: readChromeSafeStoragePassword,
		readDB:       readCookiesSQLite,
	}
}

func (r *Reader) getKey(forceRefresh bool) ([]byte, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !forceRefresh && len(r.key) == chromeKeyLen {
		return append([]byte(nil), r.key...), true, nil
	}
	password, err := r.readPassword()
	if err != nil {
		return nil, false, err
	}
	key, err := DeriveKey(password)
	clear(password)
	if err != nil {
		return nil, false, err
	}
	r.key = append([]byte(nil), key...)
	return key, false, nil
}

// ReadProfile reads, decrypts, and normalizes all transferable cookies from profileDir.
func (r *Reader) ReadProfile(ctx context.Context, profileDir string) ([]Cookie, int, error) {
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	chromeDir := r.chromeDir
	if chromeDir == "" {
		var err error
		chromeDir, err = DefaultChromeDir()
		if err != nil {
			return nil, 0, err
		}
	}
	dbPath, err := CookiesFilePath(chromeDir, profileDir)
	if err != nil {
		return nil, 0, err
	}
	metaVersion, rows, err := r.readDB(dbPath)
	if err != nil {
		return nil, 0, err
	}
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}

	needsKey := false
	for _, row := range rows {
		if row.Name != "" && row.PartitionKey == "" && len(row.EncryptedValue) > 0 {
			needsKey = true
			break
		}
	}

	var (
		key       []byte
		fromCache bool
	)
	if needsKey {
		key, fromCache, err = r.getKey(false)
		if err != nil {
			return nil, 0, err
		}
	}

	cookies, skipped, decryptedEncrypted, totalEncrypted := convertRows(rows, key, metaVersion)
	// If Chrome Safe Storage rotated while Miya stayed open, refresh the cached key once.
	if fromCache && totalEncrypted > 0 && decryptedEncrypted == 0 {
		if freshKey, _, refreshErr := r.getKey(true); refreshErr == nil {
			cookies, skipped, _, _ = convertRows(rows, freshKey, metaVersion)
		}
	}
	return cookies, skipped, nil
}

func convertRows(rows []RawCookie, key []byte, metaVersion int) (cookies []Cookie, skipped, decryptedEncrypted, totalEncrypted int) {
	cookies = make([]Cookie, 0, len(rows))
	for _, row := range rows {
		if row.Name == "" || row.PartitionKey != "" {
			continue
		}
		isEncrypted := len(row.EncryptedValue) > 0
		if isEncrypted {
			totalEncrypted++
		}
		cookie, ok := ConvertRawCookie(row, key, metaVersion)
		if !ok {
			skipped++
			continue
		}
		if isEncrypted {
			decryptedEncrypted++
		}
		cookies = append(cookies, cookie)
	}
	return cookies, skipped, decryptedEncrypted, totalEncrypted
}

type Manager struct {
	mu       sync.Mutex
	path     string
	state    State
	wake     chan struct{}
	onChange func()
}

func New(path string) *Manager {
	m := &Manager{
		path: path,
		wake: make(chan struct{}, 1),
	}
	if data, err := os.ReadFile(path); err == nil {
		var settings Settings
		if json.Unmarshal(data, &settings) == nil {
			m.state.Settings = settings
		}
	}
	return m
}

func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Manager) save(settings Settings) error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	if err := fsutil.WritePrivateFile(m.path, data); err != nil {
		return err
	}
	m.state.Settings = settings
	return nil
}

func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) notifyChanged() {
	m.mu.Lock()
	fn := m.onChange
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func validInterval(minutes int) bool {
	for _, choice := range Intervals {
		if choice == minutes {
			return true
		}
	}
	return false
}

// Configure updates enabled state, interval, and Chrome profile directory.
func (m *Manager) Configure(disabled bool, minutes int, profile string) error {
	if !validInterval(minutes) {
		return errors.New("invalid sync interval")
	}
	if profile != "" && !ValidProfileDir(profile) {
		return errors.New("invalid Chrome profile")
	}
	m.mu.Lock()
	settings := m.state.Settings
	profileChanged := settings.Profile != profile
	reEnabled := (settings.Disabled || settings.Minutes == 0) && !disabled
	settings.Disabled = disabled
	settings.Minutes = minutes
	settings.Profile = profile
	if err := m.save(settings); err != nil {
		m.mu.Unlock()
		return err
	}
	if profileChanged || reEnabled {
		m.state.LastRun = time.Time{}
		m.state.Report = Report{}
		m.state.Problem = false
		m.state.AuthDenied = false
	}
	m.mu.Unlock()
	m.signal()
	m.notifyChanged()
	return nil
}

// SyncNow performs one immediate read-and-apply cycle for the configured Chrome profile.
func (m *Manager) SyncNow(ctx context.Context, read ReadFunc, apply ApplyFunc) (Report, error) {
	m.mu.Lock()
	if m.state.Running {
		m.mu.Unlock()
		return Report{}, ErrSyncRunning
	}
	profile := m.state.Profile
	if profile == "" {
		m.mu.Unlock()
		return Report{}, ErrNoProfiles
	}
	m.state.Running = true
	m.state.AuthDenied = false
	m.mu.Unlock()
	m.notifyChanged()

	cookies, readSkipped, err := read(ctx, profile)
	var report Report
	if err == nil {
		report, err = apply(ctx, cookies)
		report.Skipped += readSkipped
	}

	m.mu.Lock()
	m.state.Running = false
	m.state.LastRun = time.Now()
	m.state.Report = report
	m.state.Problem = err != nil
	m.state.AuthDenied = errors.Is(err, ErrKeychainDenied)
	m.mu.Unlock()
	m.signal()
	m.notifyChanged()
	return report, err
}

// Start launches the background sync loop and returns a stop function.
func (m *Manager) Start(read ReadFunc, apply ApplyFunc, onChange func()) func() {
	m.mu.Lock()
	m.onChange = onChange
	m.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			state := m.State()
			if state.Disabled || state.Minutes == 0 || state.Profile == "" || state.AuthDenied {
				select {
				case <-ctx.Done():
					return
				case <-m.wake:
					continue
				}
			}

			wait := time.Duration(0)
			if !state.LastRun.IsZero() {
				interval := time.Duration(state.Minutes) * time.Minute
				if state.Problem && interval > 5*time.Minute {
					interval = 5 * time.Minute
				}
				wait = time.Until(state.LastRun.Add(interval))
			}

			if wait <= 0 {
				syncCtx, syncCancel := context.WithTimeout(ctx, 2*time.Minute)
				_, _ = m.SyncNow(syncCtx, read, apply)
				syncCancel()
				continue
			}

			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-m.wake:
				timer.Stop()
			case <-timer.C:
			}
		}
	}()

	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			cancel()
			<-done
		})
	}
}
