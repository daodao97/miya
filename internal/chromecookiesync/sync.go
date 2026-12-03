package chromecookiesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sync"
	"time"

	"miya/internal/appdir"
	"miya/internal/fsutil"
	"miya/internal/textutil"
)

const (
	DefaultMinutes = 15
	HostName       = "com.daodao.miya.cookies"
	Origin         = "chrome-extension://pnknhpicnkdfjcfjodnflocdfkckpchj/"
)

type Settings struct {
	Disabled bool   `json:"disabled,omitempty"`
	Minutes  int    `json:"minutes,omitempty"`
	Profile  string `json:"profile,omitempty"`
}

var Intervals = []int{5, DefaultMinutes, 30, 60}

type Report struct {
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
}

type State struct {
	Settings
	Running bool
	LastRun time.Time
	Report  Report
	Problem bool
}

type Manager struct {
	mu          sync.Mutex
	path        string
	state       State
	token       string
	tokenUntil  time.Time
	nextAttempt time.Time
}

func New(path string) *Manager {
	m := &Manager{path: path}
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

func (m *Manager) Configure(disabled bool, minutes int) error {
	valid := false
	for _, choice := range Intervals {
		valid = valid || choice == minutes
	}
	if !valid {
		return errors.New("invalid sync interval")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	settings := m.state.Settings
	settings.Disabled, settings.Minutes = disabled, minutes
	if err := m.save(settings); err != nil {
		return err
	}
	m.token = ""
	m.nextAttempt = time.Time{}
	return nil
}

func (m *Manager) Disconnect() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Running {
		return errors.New("sync is running")
	}
	settings := m.state.Settings
	settings.Profile = ""
	if err := m.save(settings); err != nil {
		return err
	}
	m.token = ""
	m.nextAttempt = time.Time{}
	m.state.LastRun = time.Time{}
	m.state.Report = Report{}
	m.state.Problem = false
	return nil
}

type Request struct {
	Action  string          `json:"action"`
	Profile string          `json:"profile"`
	Token   string          `json:"token,omitempty"`
	Cookies json.RawMessage `json:"cookies,omitempty"`
}

type Response struct {
	Status string `json:"status"`
	Token  string `json:"token,omitempty"`
	Report
}

func (m *Manager) Handle(ctx context.Context, req Request, apply func(context.Context, json.RawMessage) (Report, error)) Response {
	if len(req.Profile) != 36 {
		return Response{Status: "invalid"}
	}
	m.mu.Lock()
	s := &m.state
	if s.Disabled || s.Minutes == 0 {
		m.mu.Unlock()
		return Response{Status: "disabled"}
	}
	if s.Profile == "" && req.Action == "authorize" {
		settings := s.Settings
		settings.Profile = req.Profile
		if err := m.save(settings); err != nil {
			m.mu.Unlock()
			return Response{Status: "error"}
		}
	}
	if s.Profile != req.Profile {
		m.mu.Unlock()
		return Response{Status: "other_profile"}
	}
	var response Response
	switch req.Action {
	case "authorize":
		response.Status = "connected"
	case "check":
		response.Status = "waiting"
		if !s.Running && !time.Now().Before(m.nextAttempt) {
			if m.token == "" || time.Now().After(m.tokenUntil) {
				m.token, m.tokenUntil = textutil.NewID(), time.Now().Add(2*time.Minute)
			}
			response.Status, response.Token = "due", m.token
		}
	case "sync":
		if s.Running || req.Token == "" || req.Token != m.token || time.Now().After(m.tokenUntil) {
			m.mu.Unlock()
			return Response{Status: "stale"}
		}
		m.token = ""
		s.Running = true
		m.mu.Unlock()
		report, err := apply(ctx, req.Cookies)
		m.mu.Lock()
		s.Running = false
		s.LastRun, s.Report, s.Problem = time.Now(), report, err != nil
		m.nextAttempt = time.Now().Add(time.Duration(s.Minutes) * time.Minute)
		response = Response{Status: "synced", Report: report}
		if err != nil {
			response.Status = "error"
		}
	default:
		response.Status = "invalid"
	}
	m.mu.Unlock()
	return response
}

func Socket() string {
	path := filepath.Join(appdir.Dir(), "chrome-cookie-sync.sock")
	if len(path) < 100 {
		return path
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(path))
	return filepath.Join(os.TempDir(), fmt.Sprintf("miya-chrome-%d-%x.sock", os.Getuid(), hash.Sum32()))
}
