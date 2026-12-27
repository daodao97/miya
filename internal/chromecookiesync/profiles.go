package chromecookiesync

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Profile describes one local Google Chrome user profile that has a Cookies database.
type Profile struct {
	Dir         string
	Name        string
	Email       string
	Label       string
	CookiesPath string
}

// DefaultChromeDir returns the standard macOS Google Chrome user data directory.
func DefaultChromeDir() (string, error) {
	if runtime.GOOS != "darwin" {
		return "", ErrUnsupported
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", "Google", "Chrome"), nil
}

// ValidProfileDir reports whether dir is a safe single-segment Chrome profile directory name.
func ValidProfileDir(dir string) bool {
	if dir == "" || dir == "." || dir == ".." {
		return false
	}
	if strings.ContainsAny(dir, `/\`) {
		return false
	}
	return filepath.Clean(dir) == dir
}

// CookiesFilePath locates the Cookies SQLite file for profileDir inside chromeDir.
func CookiesFilePath(chromeDir, profileDir string) (string, error) {
	if chromeDir == "" || !ValidProfileDir(profileDir) {
		return "", ErrNoProfiles
	}
	for _, rel := range []string{"Cookies", filepath.Join("Network", "Cookies")} {
		candidate := filepath.Join(chromeDir, profileDir, rel)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", os.ErrNotExist
}

type localStateFile struct {
	Profile struct {
		LastUsed  string `json:"last_used"`
		InfoCache map[string]struct {
			Name     string `json:"name"`
			UserName string `json:"user_name"`
		} `json:"info_cache"`
	} `json:"profile"`
}

// DiscoverProfiles lists Chrome profiles under chromeDir that have a Cookies database.
func DiscoverProfiles(chromeDir string) ([]Profile, string, error) {
	if chromeDir == "" {
		return nil, "", ErrNoProfiles
	}
	var state localStateFile
	if data, err := os.ReadFile(filepath.Join(chromeDir, "Local State")); err == nil {
		_ = json.Unmarshal(data, &state)
	}

	seen := make(map[string]struct{})
	addCandidate := func(dir string) {
		if !ValidProfileDir(dir) || dir == "System Profile" || dir == "Guest Profile" {
			return
		}
		seen[dir] = struct{}{}
	}
	for dir := range state.Profile.InfoCache {
		addCandidate(dir)
	}
	if entries, err := os.ReadDir(chromeDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if name == "Default" || strings.HasPrefix(name, "Profile ") {
				addCandidate(name)
			}
		}
	}

	profiles := make([]Profile, 0, len(seen))
	for dir := range seen {
		cookiesPath, err := CookiesFilePath(chromeDir, dir)
		if err != nil {
			continue
		}
		info := state.Profile.InfoCache[dir]
		name := strings.TrimSpace(info.Name)
		if name == "" {
			name = dir
		}
		email := strings.TrimSpace(info.UserName)
		label := name
		if email != "" && !strings.EqualFold(email, name) {
			label = fmt.Sprintf("%s (%s)", name, email)
		}
		profiles = append(profiles, Profile{
			Dir:         dir,
			Name:        name,
			Email:       email,
			Label:       label,
			CookiesPath: cookiesPath,
		})
	}

	sort.Slice(profiles, func(i, j int) bool {
		return profileOrderLess(profiles[i].Dir, profiles[j].Dir)
	})

	// Disambiguate identical display labels so UI selects map unambiguously.
	counts := make(map[string]int, len(profiles))
	for _, p := range profiles {
		counts[p.Label]++
	}
	for i := range profiles {
		if counts[profiles[i].Label] > 1 {
			profiles[i].Label = fmt.Sprintf("%s [%s]", profiles[i].Label, profiles[i].Dir)
		}
	}

	lastUsed := state.Profile.LastUsed
	if !ValidProfileDir(lastUsed) {
		lastUsed = ""
	}
	return profiles, lastUsed, nil
}

// PickDefaultProfile chooses a sensible initial profile from discovered profiles.
func PickDefaultProfile(profiles []Profile, lastUsed string) string {
	if len(profiles) == 0 {
		return ""
	}
	if lastUsed != "" {
		for _, p := range profiles {
			if p.Dir == lastUsed {
				return p.Dir
			}
		}
	}
	for _, p := range profiles {
		if p.Dir == "Default" {
			return p.Dir
		}
	}
	return profiles[0].Dir
}

func profileOrderLess(a, b string) bool {
	if a == b {
		return false
	}
	if a == "Default" {
		return true
	}
	if b == "Default" {
		return false
	}
	na, oka := profileNumber(a)
	nb, okb := profileNumber(b)
	if oka && okb {
		return na < nb
	}
	if oka != okb {
		return oka
	}
	return a < b
}

func profileNumber(dir string) (int, bool) {
	rest, ok := strings.CutPrefix(dir, "Profile ")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	return n, err == nil
}
