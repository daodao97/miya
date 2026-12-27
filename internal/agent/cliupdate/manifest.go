package cliupdate

import (
	"path"
	"strings"
	"time"
)

var antigravityManifestBase = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/"

func antigravityManifest(goos, goarch string) string {
	return antigravityManifestBase + goos + "_" + goarch + ".json"
}

func (s spec) manifestPlan(bin, goos, goarch string, env []string) *plan {
	return &plan{
		via:         "self",
		args:        []string{bin, "update"},
		env:         env,
		manifestURL: s.manifest(goos, goarch),
		timeout:     5 * time.Minute,
	}
}

// standalonePath expects a resolved path with slash separators.
func standalonePath(real string) bool {
	for dir := range strings.SplitSeq(strings.ToLower(path.Dir(real)), "/") {
		switch dir {
		case "cellar", "caskroom", "node_modules":
			return false
		}
		if strings.HasSuffix(dir, ".app") {
			return false
		}
	}
	return true
}
