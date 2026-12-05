package icon

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"golang.org/x/net/html"
)

const configLimit = 96 << 10

func declaredIcons(root *os.Root, path, name string) []string {
	dir := filepath.Dir(path)
	switch name {
	case "index.html":
		return htmlIcons(root, path)
	case "androidmanifest.xml":
		return androidIcons(root, path)
	case "package.json", "electron-builder.json", "electron-builder.yaml", "electron-builder.yml":
		return electronIcons(root, path, name)
	}
	if name == "manifest.json" || strings.HasSuffix(name, ".webmanifest") {
		return manifestIcons(root, path, dir)
	}

	var refs []string
	switch name {
	case "mygo.json", "nsgo.json":
		var config struct{ Icon string }
		if json.Unmarshal(readFile(root, path, configLimit, true), &config) == nil {
			refs = []string{config.Icon}
		}
	case "tauri.conf.json":
		var config struct{ Bundle struct{ Icon []string } }
		if json.Unmarshal(readFile(root, path, configLimit, true), &config) == nil {
			refs = config.Bundle.Icon
		}
	case "flutter_launcher_icons.yaml", "pubspec.yaml":
		var config struct {
			Icons struct {
				Path string `yaml:"image_path"`
			} `yaml:"flutter_launcher_icons"`
		}
		if data := readFile(root, path, configLimit, true); data != nil && yaml.Unmarshal(data, &config) == nil {
			refs = []string{config.Icons.Path}
		}
	}
	return configPaths(dir, refs...)
}

func configPaths(dir string, refs ...string) []string {
	var paths []string
	for _, ref := range refs {
		ref = filepath.FromSlash(ref)
		if ref == "" || filepath.IsAbs(ref) || strings.ContainsAny(ref, ":\x00") {
			continue
		}
		if path := filepath.Join(dir, ref); filepath.IsLocal(path) {
			paths = append(paths, path)
		}
	}
	return paths
}

type electronBuild struct {
	Icon        string
	Mac         struct{ Icon string }
	Win         struct{ Icon string }
	Linux       struct{ Icon string }
	Directories struct {
		BuildResources string `yaml:"buildResources"`
	}
}

func electronIcons(root *os.Root, path, name string) []string {
	data := readFile(root, path, configLimit, true)
	dir := filepath.Dir(path)
	var config electronBuild
	switch name {
	case "package.json":
		var pkg struct {
			Build           electronBuild
			Dependencies    map[string]string
			DevDependencies map[string]string
		}
		if json.Unmarshal(data, &pkg) != nil {
			return nil
		}
		config = pkg.Build
		if config == (electronBuild{}) && pkg.Dependencies["electron-builder"] == "" && pkg.DevDependencies["electron-builder"] == "" {
			return nil
		}
	case "electron-builder.json":
		if json.Unmarshal(data, &config) != nil {
			return nil
		}
	default:
		if data == nil || yaml.Unmarshal(data, &config) != nil {
			return nil
		}
	}
	resourceDir := config.Directories.BuildResources
	if resourceDir == "" {
		resourceDir = "build"
	}
	if !filepath.IsLocal(filepath.FromSlash(resourceDir)) {
		return nil
	}
	resources := filepath.Join(dir, filepath.FromSlash(resourceDir))
	refs := []string{config.Icon, config.Mac.Icon, config.Win.Icon, config.Linux.Icon}
	paths := configPaths(dir, refs...)
	paths = append(paths, configPaths(resources, refs...)...)
	return append(paths, configPaths(resources, "icon.svg", "icon.png", "icon.icns", "icon.ico")...)
}

func htmlIcons(root *os.Root, path string) []string {
	dir := filepath.Dir(path)
	parser := html.NewTokenizer(bytes.NewReader(readFile(root, path, configLimit, false)))
	var icons, manifests []string
	for len(icons)+len(manifests) < 12 {
		switch parser.Next() {
		case html.ErrorToken:
			return append(icons, manifests...)
		case html.EndTagToken:
			if parser.Token().Data == "head" {
				return append(icons, manifests...)
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := parser.Token()
			if tag.Data == "body" {
				return append(icons, manifests...)
			}
			if tag.Data != "link" {
				continue
			}
			var rel, href string
			for _, attr := range tag.Attr {
				switch attr.Key {
				case "rel":
					rel = strings.ToLower(attr.Val)
				case "href":
					href = attr.Val
				}
			}
			rels := strings.Fields(rel)
			paths := webPaths(dir, dir, href)
			switch {
			case slices.Contains(rels, "manifest"):
				for _, manifest := range paths {
					manifests = append(manifests, manifestIcons(root, manifest, dir)...)
				}
			case slices.Contains(rels, "icon"), slices.Contains(rels, "apple-touch-icon"), slices.Contains(rels, "mask-icon"):
				icons = append(icons, paths...)
			}
		}
	}
	return append(icons, manifests...)
}

// Web URLs resolve against the page or manifest. Static asset directories
// serve URLs from their own root in common frontend setups.
func webPaths(dir, webRoot, ref string) []string {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil || u.Path == "" || u.IsAbs() || u.Host != "" || strings.HasPrefix(ref, "//") || strings.ContainsAny(u.Path, "\\:\x00") {
		return nil
	}
	asset := filepath.FromSlash(u.Path)
	if !strings.HasPrefix(u.Path, "/") {
		if path := filepath.Join(dir, asset); filepath.IsLocal(path) {
			return append([]string{path}, configPaths(dir, filepath.Join("public", asset), filepath.Join("static", asset))...)
		}
		return nil
	}
	asset = filepath.FromSlash(strings.TrimLeft(u.Path, "/"))
	return configPaths(webRoot, asset, filepath.Join("public", asset), filepath.Join("static", asset))
}

func manifestIcons(root *os.Root, path, webRoot string) []string {
	var manifest struct {
		ManifestVersion int `json:"manifest_version"`
		Icons           json.RawMessage
		Action          struct {
			DefaultIcon json.RawMessage `json:"default_icon"`
		}
	}
	if json.Unmarshal(readFile(root, path, configLimit, true), &manifest) != nil {
		return nil
	}
	dir := filepath.Dir(path)
	if manifest.ManifestVersion == 0 {
		var icons []struct{ Src, Purpose string }
		if json.Unmarshal(manifest.Icons, &icons) != nil {
			return nil
		}
		var paths, fallback []string
		for _, icon := range icons[:min(len(icons), 16)] {
			resolved := webPaths(dir, webRoot, icon.Src)
			purpose := strings.Fields(icon.Purpose)
			if len(purpose) == 0 || slices.Contains(purpose, "any") {
				paths = append(paths, resolved...)
			} else {
				fallback = append(fallback, resolved...)
			}
		}
		return append(paths, fallback...)
	}

	var sizes map[string]string
	if json.Unmarshal(manifest.Icons, &sizes) == nil && len(sizes) > 0 {
		return configPaths(dir, extensionIconPaths(sizes)...)
	}
	var single string
	if json.Unmarshal(manifest.Action.DefaultIcon, &single) == nil {
		return configPaths(dir, single)
	}
	if json.Unmarshal(manifest.Action.DefaultIcon, &sizes) == nil {
		return configPaths(dir, extensionIconPaths(sizes)...)
	}
	return nil
}

func extensionIconPaths(icons map[string]string) []string {
	type entry struct {
		size int
		path string
	}
	var entries []entry
	for size, path := range icons {
		if pixels, err := strconv.Atoi(size); err == nil && pixels > 0 && pixels <= 4096 && path != "" {
			entries = append(entries, entry{pixels, path})
		}
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if a.size != b.size {
			return b.size - a.size
		}
		return strings.Compare(a.path, b.path)
	})
	var result []string
	for _, e := range entries[:min(len(entries), 8)] {
		result = append(result, e.path)
	}
	return result
}

func androidIcons(root *os.Root, path string) []string {
	var manifest struct {
		App struct {
			Icon      string `xml:"http://schemas.android.com/apk/res/android icon,attr"`
			RoundIcon string `xml:"http://schemas.android.com/apk/res/android roundIcon,attr"`
		} `xml:"application"`
	}
	if xml.Unmarshal(readFile(root, path, configLimit, true), &manifest) != nil {
		return nil
	}
	var paths []string
	res := filepath.Join(filepath.Dir(path), "res")
	for _, ref := range []string{manifest.App.Icon, manifest.App.RoundIcon} {
		kind, name, ok := strings.Cut(strings.TrimPrefix(ref, "@"), "/")
		if !ok || kind != "mipmap" && kind != "drawable" || name == "" || filepath.Base(name) != name {
			continue
		}
		for _, density := range []string{"-xxxhdpi", "-xxhdpi", "-xhdpi", "-hdpi", "-mdpi", ""} {
			for _, ext := range []string{".png", ".webp", ".jpg"} {
				paths = append(paths, filepath.Join(res, kind+density, name+ext))
			}
		}
	}
	return paths
}
