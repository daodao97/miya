package icon

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

const (
	mark      = `<svg viewBox="0 0 24 24"><path fill="currentColor" d="M2 4h20v4H14v12h-4V8H2z"/></svg>`
	denseMark = `<svg viewBox="0 0 24 24"><path fill="currentColor" d="M1 1h22v10H1z M1 13h22v10H1z"/></svg>`
)

func TestProjectIconFindsReadmeMarkAndPrefersOverride(t *testing.T) {
	root := t.TempDir()
	put := func(rel, data string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put("README.md", `<img src="https://example.test/badge.svg"><img src="./docs/brand.svg?rev=1">`)
	put("docs/brand.svg", mark)
	put("assets/aster-logo.svg", denseMark)
	put("node_modules/aster-logo.svg", denseMark)
	put("assets/aster-logo-draft.svg", denseMark)
	folder, err := projectRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	options := candidates(t.Context(), folder, "Aster")
	if len(options) != 2 || options[0].path != filepath.Join("docs", "brand.svg") {
		t.Fatalf("unexpected candidate order: %+v", options)
	}

	for _, test := range []struct{ override, want string }{
		{"", mark},
		{denseMark, denseMark},
		{`<svg viewBox="0 0 24 24"><rect width="24" height="24"/></svg>`, mark},
	} {
		put(Override, test.override)
		got := Load(t.Context(), root, "Aster")
		want := decodeGraphic([]byte(test.want), ".svg")
		if got == nil || want == nil || !got.Template || got.Image.Bounds() != want.Image.Bounds() {
			t.Fatalf("override %q: got %v want %v", test.override, got, want)
		}
	}
}

func TestProjectIconFindsOpaqueAppIcon(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "Apps", "Mac", "Assets.xcassets", "AppIcon.appiconset")
	if err := os.MkdirAll(folder, 0755); err != nil {
		t.Fatal(err)
	}
	for name, side := range map[string]int{"16x16.png": 16, "256x256.png": 256} {
		pixels := image.NewRGBA(image.Rect(0, 0, side, side))
		draw.Draw(pixels, pixels.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
		draw.Draw(pixels, image.Rect(side/4, side/4, 3*side/4, side/2), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(pixels, image.Rect(3*side/8, side/2, 5*side/8, 3*side/4), image.NewUniform(color.White), image.Point{}, draw.Src)
		file, err := os.Create(filepath.Join(folder, name))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(file, pixels)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("PNG fixture: %v, %v", err, closeErr)
		}
	}
	project, err := projectRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer project.Close()
	options := candidates(t.Context(), project, "")
	if len(options) != 1 || filepath.Base(options[0].path) != "256x256.png" {
		t.Fatalf("unexpected app icon candidates: %+v", options)
	}
	if got := Load(t.Context(), root, ""); got == nil || got.Template || got.Image.Bounds().Dx() != canvas {
		t.Fatalf("expected the full app icon with its original contrast, got %v", got)
	} else if mask := got.Mask(); mask == nil || mask.Bounds().Dx() != 64 {
		t.Fatalf("expected the old client to receive the extracted foreground, got %v", mask)
	}
}

func TestProjectIconRejectsReadmeSymlinkOutsideProject(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "logo.svg")
	if err := os.WriteFile(outside, []byte(mark), 0644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "logo.svg")); err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("![Logo](logo.svg)"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := Load(context.Background(), root, ""); got != nil {
		t.Fatal("used an image outside the project")
	}
}

func TestProjectIconFindsWebsiteBundleAndDeclaredAssets(t *testing.T) {
	var picture bytes.Buffer
	pixels := image.NewRGBA(image.Rect(0, 0, 32, 32))
	draw.Draw(pixels, pixels.Bounds(), image.NewUniform(color.NRGBA{R: 40, G: 96, B: 205, A: 255}), image.Point{}, draw.Src)
	draw.Draw(pixels, image.Rect(10, 8, 20, 24), image.NewUniform(color.White), image.Point{}, draw.Src)
	if err := png.Encode(&picture, pixels); err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 16)
	copy(header, "icns")
	copy(header[8:], "icp5")
	binary.BigEndian.PutUint32(header[4:], uint32(len(header)+picture.Len()))
	binary.BigEndian.PutUint32(header[12:], uint32(8+picture.Len()))
	icns := append(header, picture.Bytes()...)

	tests := []struct {
		name  string
		files map[string][]byte
		want  string
	}{
		{"website favicon", map[string][]byte{"website/public/favicon.svg": []byte(mark)}, "website/public/favicon.svg"},
		{"website logo", map[string][]byte{"website/src/assets/logo.svg": []byte(mark)}, "website/src/assets/logo.svg"},
		{"macOS bundle image", map[string][]byte{
			"README.md":              []byte("![App window](docs/images/window.png)"),
			"docs/images/window.png": picture.Bytes(),
			"packaging/AppIcon.icns": icns,
		}, "packaging/AppIcon.icns"},
		{"root declared image", map[string][]byte{
			"mygo.json":      []byte(`{"icon": "assets/app.png"}`),
			"assets/app.png": picture.Bytes(),
		}, "assets/app.png"},
		{"shipping icon ahead of another sub-app", map[string][]byte{
			"mobile-app/pubspec.yaml":             []byte("flutter_launcher_icons:\n  image_path: assets/icon/app_icon.png\n"),
			"mobile-app/assets/icon/app_icon.png": picture.Bytes(),
			"apps/mobile/macos/Runner/Assets.xcassets/AppIcon.appiconset/app_icon_32.png": picture.Bytes(),
		}, "apps/mobile/macos/Runner/Assets.xcassets/AppIcon.appiconset/app_icon_32.png"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := t.TempDir()
			for name, data := range test.files {
				dest := filepath.Join(path, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dest, data, 0644); err != nil {
					t.Fatal(err)
				}
			}
			root, err := projectRoot(path)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			options := candidates(t.Context(), root, "")
			if len(options) == 0 || options[0].path != filepath.FromSlash(test.want) {
				t.Fatalf("expected %s, found %+v", test.want, options)
			}
			loaded := Load(t.Context(), path, "")
			if loaded == nil {
				t.Fatal("the asset could not be rendered")
			}
			if filepath.Ext(test.want) != ".svg" {
				r, _, b, _ := loaded.Image.At(2, 2).RGBA()
				if loaded.Template || b <= r {
					t.Fatal("the app icon lost its original colors")
				}
			}
		})
	}
}
