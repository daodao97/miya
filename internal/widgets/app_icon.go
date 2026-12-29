package widgets

import (
	"embed"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	agentmeta "miya/internal/agent/catalog"
)

//go:embed assets/apps/*.svg
var appIcons embed.FS

var (
	appIconMu    sync.Mutex
	appIconCache = map[string]*ui.SVG{}
)

func appSVG(name string) *ui.SVG {
	appIconMu.Lock()
	defer appIconMu.Unlock()
	if s, ok := appIconCache[name]; ok {
		return s
	}
	data, err := appIcons.ReadFile("assets/apps/" + name + ".svg")
	if err != nil {
		appIconCache[name] = nil
		return nil
	}
	s := ui.MustParseSVG(data)
	appIconCache[name] = s
	return s
}

// HasAppIcon reports whether an embedded brand or agent logo exists for id.
func HasAppIcon(id string) bool {
	if id == "" {
		return false
	}
	if _, ok := agentmeta.Lookup(id); ok {
		return true
	}
	return appSVG(id) != nil
}

// AppIcon renders a brand logo for a running command/application (e.g. python,
// go, nodejs, docker, git) or a known coding agent, returning false if id is
// not recognized. Multi-color SVGs keep their brand fills while currentColor
// paths adapt automatically to the active Light/Dark ink color.
func AppIcon(id string, size float32) bool {
	if id == "" {
		return false
	}
	if _, ok := agentmeta.Lookup(id); ok {
		AgentIcon(id, size)
		return true
	}
	svg := appSVG(id)
	if svg == nil {
		return false
	}
	ui.Image(svg).Style(style.Width(size), style.Height(size), style.TextColor(Ink), style.NoShrink(true))
	return true
}

// AppIconIDs returns every embedded application logo identifier (without .svg).
func AppIconIDs() []string {
	entries, err := appIcons.ReadDir("assets/apps")
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".svg") {
			continue
		}
		out = append(out, strings.TrimSuffix(entry.Name(), ".svg"))
	}
	return out
}
