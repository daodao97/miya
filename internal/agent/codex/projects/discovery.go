package projects

import (
	"os"
	"path/filepath"
	"regexp"
)

var trustedProjectRE = regexp.MustCompile(`(?m)^\[projects\."([^"]+)"\]`)

func Trusted() []string {
	var paths []string
	home, err := os.UserHomeDir()
	if err == nil {
		if data, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); err == nil {
			for _, match := range trustedProjectRE.FindAllStringSubmatch(string(data), -1) {
				if len(match) > 1 {
					paths = append(paths, match[1])
				}
			}
		}
	}

	return paths
}
