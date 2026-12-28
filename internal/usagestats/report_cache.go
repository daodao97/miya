package usagestats

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"strings"

	"miya/internal/fsutil"
)

// Keep the small daily totals separate from the per-file event cache. Restoring
// the Usage pane must not walk the log directories or decode individual turns.
type cachedReport struct {
	Version int               `json:"version"`
	Sources [sha256.Size]byte `json:"sources"`
	Report  Report            `json:"report"`
}

func (s Sources) reportPath() string {
	return strings.TrimSuffix(s.CachePath, ".json") + ".report.json"
}

func (s Sources) sourceKey() [sha256.Size]byte {
	// A change of profile or agent home can change the set of logs included.
	data, _ := json.Marshal(s)
	return sha256.Sum256(data)
}

// CachedReport returns the last complete scan for these sources, even when it
// is due for a refresh. A missing or incompatible snapshot is a cache miss.
func (s Sources) CachedReport() (Report, bool) {
	if s.CachePath == "" {
		return Report{}, false
	}
	data, err := os.ReadFile(s.reportPath())
	if err != nil {
		return Report{}, false
	}
	var cached cachedReport
	if json.Unmarshal(data, &cached) != nil || cached.Version != cacheVersion ||
		cached.Sources != s.sourceKey() || cached.Report.GeneratedAt.IsZero() {
		return Report{}, false
	}
	return cached.Report, true
}

func (s Sources) saveReport(r Report) {
	if s.CachePath != "" {
		_ = fsutil.WritePrivateJSON(s.reportPath(), cachedReport{
			Version: cacheVersion,
			Sources: s.sourceKey(),
			Report:  r,
		})
	}
}
