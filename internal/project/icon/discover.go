// Package icon finds a project logo and prepares it for the sidebar.
package icon

import (
	"context"
	"encoding/binary"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const (
	Override = ".miya/icon.svg"
	maxSVG   = 200 << 10
	maxImage = 4 << 20
)

var (
	readmeImage     = regexp.MustCompile(`(?i)<img\b[^>]*?\s+src\s*=\s*["']([^"']+)["']|!\[[^\]]*\]\(\s*<?([^\s)>]+)`)
	excludedFolders = wordSet("node_modules vendor pods deps third_party thirdparty build dist out target deriveddata deriveddata.noindex coverage tmp temp references reference upstream examples example samples sample demo demos fixtures test tests testdata __tests__ screenshots snapshots artifacts backups backup archive legacy")
	assetFolders    = wordSet("assets asset images image img icons icon app-icon app-icons logo logos brand branding media public static resources resource res drawable mipmap docs doc design src app apps web website client frontend ui desktop mobile mobile-app mac macos ios android packaging runner src-tauri main .github")
	foreignNames    = wordSet("react vite vue svelte next nuxt vercel tauri electron github docker npm yarn pnpm android apple windows linux chrome golang openai claude")
	variantWords    = wordSet("logo icon app appicon mark symbol glyph emblem favicon brand dark light white black mono color transparent outline filled small large full square round final primary alt")
	draftName       = regexp.MustCompile(`(?i)candidate|concept|preview|comparison|screen.?shot|draft|mockup|banner|cover|og-image|placeholder|sprite|background|splash`)
	readmeCapture   = regexp.MustCompile(`(?:^|[-_.])(?:window|popover|hero|workspace|demo)(?:$|[-_.])`)
	iconSize        = regexp.MustCompile(`^\d+(x\d+)?$`)
)

type candidate struct {
	path  string
	score int
	size  int64
}

func candidates(ctx context.Context, root *os.Root, projectName string) []candidate {
	ranked := make(map[string]candidate)
	names := []string{compact(filepath.Base(root.Name())), compact(projectName)}
	add := func(path string, bonus int, declared bool) bool {
		item, ok := rate(root, path, names, bonus, declared)
		if previous, exists := ranked[path]; ok && (!exists || item.score > previous.score) {
			ranked[path] = item
		}
		return ok
	}
	type directory struct {
		path  string
		depth int
	}
	queue := []directory{{".", 0}}
	for i := 0; i < len(queue) && i < 400 && ctx.Err() == nil; i++ {
		dir := queue[i]
		file, err := root.Open(dir.path)
		if err != nil {
			continue
		}
		entries, _ := file.ReadDir(2048)
		file.Close()

		var largest candidate
		for _, entry := range entries {
			name := strings.ToLower(entry.Name())
			path := filepath.Join(dir.path, entry.Name())
			if entry.IsDir() {
				if len(queue) >= 400 || skipFolder(name) {
					continue
				}
				depth := dir.depth
				if !iconSet(name) && !strings.HasSuffix(name, ".xcassets") {
					depth++
				}
				if depth <= 5 {
					queue = append(queue, directory{path, depth})
				}
				continue
			}
			if !entry.Type().IsRegular() {
				continue
			}
			if dir.path == "." && name == "readme.md" {
				for i, path := range readmePaths(root, path) {
					add(path, []int{100, 40}[i], false)
				}
			}
			if paths := declaredIcons(root, path, name); len(paths) > 0 {
				// A declaration from the main app should beat a build icon
				// from a nested demo, admin panel, or secondary client.
				bonus := max(15, 70-20*dir.depth)
				if dir.depth == 0 {
					bonus = 180
				}
				rank := 0
				for _, path := range paths {
					if add(path, bonus-min(rank*3, 12), true) {
						rank++
					}
				}
			}
			if iconSet(dir.path) {
				if item, ok := rate(root, path, names, 0, false); ok && (item.size > largest.size || item.size == largest.size && item.path < largest.path) {
					largest = item
				}
				continue
			}
			add(path, 0, false)
		}
		if largest.path != "" {
			if previous, ok := ranked[largest.path]; !ok || largest.score > previous.score {
				ranked[largest.path] = largest
			}
		}
	}
	var result []candidate
	for _, item := range ranked {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].score != result[j].score {
			return result[i].score > result[j].score
		}
		return result[i].path < result[j].path
	})
	return result[:min(6, len(result))]
}

func rate(root *os.Root, path string, names []string, bonus int, declared bool) (candidate, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if !iconExtension(ext) {
		return candidate{}, false
	}
	stem := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	if !declared && draftName.MatchString(stem) {
		return candidate{}, false
	}
	score, inIconSet, named := bonus, false, false
	for folder := range strings.SplitSeq(filepath.ToSlash(filepath.Dir(path)), "/") {
		folder = strings.ToLower(folder)
		switch {
		case folder == ".":
		case declared && folder == "build":
		case skipFolder(folder):
			return candidate{}, false
		case iconSet(folder):
			score += 75
			inIconSet = true
		case strings.HasSuffix(folder, ".xcassets"):
		case folder == "brand" || folder == "branding" || folder == "logos":
			score += 20
		case assetFolders[folder] || strings.HasPrefix(folder, "mipmap-") || strings.HasPrefix(folder, "drawable-"):
			score += 4
		default:
			score -= 15
		}
	}
	browserIcon := strings.HasPrefix(stem, "favicon") || strings.HasPrefix(stem, "apple-touch-icon") || stem == "apple-icon"
	switch {
	case strings.Contains(stem, "logo"):
		score += 40
		named = true
	case strings.Contains(stem, "mark") || strings.Contains(stem, "symbol") || strings.Contains(stem, "emblem"):
		score += 32
		named = true
	case strings.Contains(stem, "icon"):
		score += 30
		named = true
	}
	projectMatch := false
	for _, name := range names {
		if len([]rune(name)) >= 3 && strings.Contains(compact(stem), name) {
			score += 50
			named, projectMatch = true, true
			break
		}
	}
	if !declared && !projectMatch && !inIconSet && !browserIcon {
		unmatched := false
		for _, word := range strings.FieldsFunc(stem, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if foreignNames[word] {
				return candidate{}, false
			}
			unmatched = unmatched || !variantWords[word] && !iconSize.MatchString(word)
		}
		if unmatched && bonus == 0 {
			score -= 16
		}
	}
	if ext == ".svg" {
		score += 8
	} else if ext == ".icns" || ext == ".ico" {
		score += 16
	}
	if declared {
		score = max(score, 30)
	}
	if score < 30 || !declared && !inIconSet && !named && (ext == ".webp" || ext == ".jpg" || ext == ".jpeg") {
		return candidate{}, false
	}
	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > int64(fileLimit(path)) {
		return candidate{}, false
	}
	// A bare reference in a README may be a screenshot. Only consider an
	// unnamed PNG without transparency when it belongs to an app icon set.
	if ext == ".png" {
		data := readFile(root, path, 26, false)
		if len(data) < 26 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
			return candidate{}, false
		}
		w, h := int(binary.BigEndian.Uint32(data[16:20])), int(binary.BigEndian.Uint32(data[20:24]))
		if !validPNGSize(w, h) || !declared && !inIconSet && !named && data[25] != 3 && data[25] != 4 && data[25] != 6 {
			return candidate{}, false
		}
	}
	return candidate{path, score, info.Size()}, true
}

func readmePaths(root *os.Root, path string) []string {
	data := readFile(root, path, 8192, false)
	var paths []string
	for _, match := range readmeImage.FindAllStringSubmatch(string(data), -1) {
		source := match[1]
		if source == "" {
			source = match[2]
		}
		source, _, _ = strings.Cut(source, "#")
		source, _, _ = strings.Cut(source, "?")
		if strings.Contains(source, ":") || strings.HasPrefix(source, "//") {
			continue
		}
		source = filepath.Clean(filepath.FromSlash(strings.TrimPrefix(source, "/")))
		ext := filepath.Ext(source)
		if !iconExtension(strings.ToLower(ext)) {
			continue
		}
		stem := strings.ToLower(strings.TrimSuffix(filepath.Base(source), ext))
		if readmeCapture.MatchString(stem) || draftName.MatchString(stem) {
			continue
		}
		if filepath.IsLocal(source) {
			paths = append(paths, source)
			if len(paths) == 2 {
				break
			}
		}
	}
	return paths
}

func iconExtension(ext string) bool {
	switch ext {
	case ".svg", ".png", ".icns", ".ico", ".webp", ".jpg", ".jpeg":
		return true
	}
	return false
}

func readFile(root *os.Root, path string, limit int, whole bool) []byte {
	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := root.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	size := limit
	if whole {
		size++
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(size)))
	if err != nil || whole && len(data) > limit {
		return nil
	}
	return data
}

func fileLimit(path string) int {
	if strings.EqualFold(filepath.Ext(path), ".svg") {
		return maxSVG
	}
	return maxImage
}

func skipFolder(name string) bool {
	return excludedFolders[name] || strings.HasPrefix(name, ".") && name != ".github"
}

func iconSet(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, ".appiconset") || strings.HasSuffix(name, ".iconset")
}

func wordSet(words string) map[string]bool {
	set := make(map[string]bool)
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

func compact(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, name)
}

func projectRoot(path string) (*os.Root, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	for _, folder := range []string{os.Getenv("HOME"), os.TempDir(), "/tmp"} {
		if folder != "" {
			if skip, err := filepath.EvalSymlinks(folder); err == nil && skip == resolved {
				return nil, fs.ErrInvalid
			}
		}
	}
	if !filepath.IsAbs(resolved) || filepath.Dir(resolved) == resolved {
		return nil, fs.ErrInvalid
	}
	return os.OpenRoot(resolved)
}
