package icon

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestDeclaredProjectIcons(t *testing.T) {
	picture := image.NewRGBA(image.Rect(0, 0, 32, 32))
	draw.Draw(picture, picture.Bounds(), image.NewUniform(color.NRGBA{R: 15, G: 65, B: 195, A: 255}), image.Point{}, draw.Src)
	draw.Draw(picture, image.Rect(10, 8, 20, 24), image.NewUniform(color.White), image.Point{}, draw.Src)
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, picture); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, config, body, asset string
		data                      []byte
	}{
		{"HTML favicon", "apps/site/index.html", `<head><link rel="shortcut icon" href="https://outside.example/icon.png"><link href="/mark.ico?v=2" rel="shortcut icon"></head>`, "apps/site/public/mark.ico", testICO(pngData.Bytes(), 32)},
		{"Next favicon", "", "", "app/favicon.ico", testICO(pngData.Bytes(), 32)},
		{"Web app manifest", "public/site.webmanifest", `{"icons":[{"src":"/assets/tile.png","purpose":"any"}]}`, "public/assets/tile.png", pngData.Bytes()},
		{"Chrome extension", "manifest.json", `{"manifest_version":3,"icons":{"48":"images/tile.png"}}`, "images/tile.png", pngData.Bytes()},
		{"Chrome action", "manifest.json", `{"manifest_version":3,"action":{"default_icon":{"32":"images/tile.png"}}}`, "images/tile.png", pngData.Bytes()},
		{"Tauri", "src-tauri/tauri.conf.json", `{"bundle":{"icon":["icons/tile.png"]}}`, "src-tauri/icons/tile.png", pngData.Bytes()},
		{"Electron default resource", "package.json", `{"devDependencies":{"electron-builder":"1.0.0"}}`, "build/icon.png", pngData.Bytes()},
		{"Electron YAML resource", "electron-builder.yml", "directories:\n  buildResources: packaging\nwin:\n  icon: tile.png", "packaging/tile.png", pngData.Bytes()},
		{"Android launcher", "app/src/main/AndroidManifest.xml", `<manifest xmlns:android="http://schemas.android.com/apk/res/android"><application android:icon="@mipmap/product"/></manifest>`, "app/src/main/res/mipmap-xhdpi/product.png", pngData.Bytes()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			put := func(name string, data []byte) {
				t.Helper()
				path := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if test.config != "" {
				put(test.config, []byte(test.body))
			}
			put(test.asset, test.data)
			graphic := Load(t.Context(), dir, "Fixture")
			if graphic == nil || graphic.Template {
				t.Fatal("did not load the original color icon")
			}
		})
	}
}

func TestICOUsesBitmapTransparencyMask(t *testing.T) {
	const side = 16
	const pixelsLen = side * side * 4
	maskStride := (side + 31) / 32 * 4
	dib := make([]byte, 40+pixelsLen+side*maskStride)
	le := binary.LittleEndian
	le.PutUint32(dib, 40)
	le.PutUint32(dib[4:], side)
	le.PutUint32(dib[8:], 2*side)
	le.PutUint16(dib[12:], 1)
	le.PutUint16(dib[14:], 32)
	for i := 40; i < 40+pixelsLen; i += 4 {
		dib[i] = 255
	}
	dib[40+pixelsLen] = 0x80
	pixels := decodeICO(testICO(dib, side))
	if pixels == nil {
		t.Fatal("could not decode bitmap ICO")
	}
	if _, _, _, a := pixels.At(0, side-1).RGBA(); a != 0 {
		t.Fatal("ICO transparency mask was ignored")
	}
	if r, g, b, a := pixels.At(1, side-1).RGBA(); r != 0 || g != 0 || b != 65535 || a != 65535 {
		t.Fatal("unexpected ICO pixel color")
	}
}

func TestMainBrandBeatsNestedWebsiteFavicon(t *testing.T) {
	path := t.TempDir()
	files := map[string]string{
		"frontend/public/logo.svg":         mark,
		"admin/adminui/index.html":         `<link rel="icon" href="/favicon.svg">`,
		"admin/adminui/public/favicon.svg": denseMark,
	}
	for name, body := range files {
		target := filepath.Join(path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := projectRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	found := candidates(t.Context(), root, "Fixture")
	if len(found) != 2 || filepath.ToSlash(found[0].path) != "frontend/public/logo.svg" {
		t.Fatalf("unexpected logo ranking: %+v", found)
	}
}

func testICO(data []byte, side uint8) []byte {
	header := make([]byte, 22)
	le := binary.LittleEndian
	le.PutUint16(header[2:], 1)
	le.PutUint16(header[4:], 1)
	header[6], header[7] = side, side
	le.PutUint16(header[12:], 32)
	le.PutUint32(header[14:], uint32(len(data)))
	le.PutUint32(header[18:], uint32(len(header)))
	return append(header, data...)
}
