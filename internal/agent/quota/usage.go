// Package quota defines subscription readings and provider contracts.
package quota

import (
	"fmt"
	"math"
	"strings"
	"time"

	"miya/internal/agent/account"
	"miya/locales"
)

type Window struct {
	Name  string
	Used  float64
	Reset string
	// Structured times are retained for pacing; display strings may omit
	// the year or use a locale and must not be parsed back into timestamps.
	DurationMins int64
	ResetsAt     int64
}

// WindowGroupSeparator joins an upstream group name and a window label.
const WindowGroupSeparator = " · "

// WindowDurationName returns the source name for a quota window's duration.
func WindowDurationName(minutes int64, fallback string) string {
	switch {
	case minutes <= 0:
		return fallback
	case minutes%1440 == 0:
		return fmt.Sprintf("%d days", minutes/1440)
	case minutes%60 == 0:
		return fmt.Sprintf("%d hours", minutes/60)
	default:
		return fmt.Sprintf("%d minutes", minutes)
	}
}

// WindowLabel localizes the window name while preserving the upstream group.
func WindowLabel(name string) string {
	if i := strings.LastIndex(name, WindowGroupSeparator); i >= 0 {
		i += len(WindowGroupSeparator)
		return name[:i] + locales.T(name[i:])
	}
	return locales.T(name)
}

func FormatResetTime(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).Local().Format("01-02 15:04")
}

type Target struct {
	Agent       string
	ProfileID   string
	ProfileName string
	Binary      string
	Home        string
	Env         []string
	Legacy      bool
}

type Reading struct {
	Agent       string
	ProfileID   string `json:"profileId,omitempty"`
	ProfileName string `json:"profileName,omitempty"`
	Plan        string
	Windows     []Window
	At          time.Time
	Error       string
	Resets      *account.ResetCreditsSummary
	// SignedIn records a verified account even when the provider returns no quota.
	SignedIn bool `json:",omitempty"`
	// Identity and config location are held in memory to bind a confirmed reset
	// to the account that was displayed, even if the CLI signs in elsewhere.
	AccountKey string
	Account    string
	Home       string
}

func Percent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Max(0, math.Min(100, v))
}
