package integration

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/widgets"
	"miya/locales"
)

func makeMockupPNG(t *testing.T, dir, name string, bg, accent color.RGBA) string {
	t.Helper()
	const w, h = 480, 300
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := bg
			if y < 38 {
				c = accent
			} else if x > 24 && x < 160 && y > 56 && y < h-24 {
				c = color.RGBA{R: uint8((int(bg.R) + int(accent.R)) / 2), G: uint8((int(bg.G) + int(accent.G)) / 2), B: uint8((int(bg.B) + int(accent.B)) / 2), A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// MIYA_SNAPSHOT=/tmp/miya-snap go test ./tests/integration -run TestGeneratedImagesSnapshots
func TestGeneratedImagesSnapshots(t *testing.T) {
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		t.Skip("set MIYA_SNAPSHOT")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	prevLocale := locales.Current()
	locales.SetCurrent("zh-Hans")
	t.Cleanup(func() { locales.SetCurrent(prevLocale) })
	t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })

	imgDir := t.TempDir()
	img1 := "file://" + makeMockupPNG(t, imgDir, "concept-1.png", color.RGBA{R: 244, G: 246, B: 250, A: 255}, color.RGBA{R: 48, G: 122, B: 230, A: 255})
	img2 := "file://" + makeMockupPNG(t, imgDir, "concept-2.png", color.RGBA{R: 245, G: 248, B: 245, A: 255}, color.RGBA{R: 46, G: 158, B: 102, A: 255})
	img3 := "file://" + makeMockupPNG(t, imgDir, "concept-3.png", color.RGBA{R: 248, G: 245, B: 242, A: 255}, color.RGBA{R: 204, G: 118, B: 46, A: 255})

	now := time.Now().UnixMilli()
	thread := model.Thread{
		ID: 1, Agent: catalog.Codex, ServerID: "t-img", Title: "远程空间管理交互方案",
		Busy: true, TurnID: "turn-1", HistoryLoaded: true, Loaded: true,
		StartedAtMs: now - 140_000, LastOutputAtMs: now, TurnOutputTokens: new(1240),
		Queue: []model.QueuedMessage{
			{ID: 11, SendRequest: model.SendRequest{Text: "而且连接远程也应该区分远程工作区和仅使用远程 Agent"}},
		},
		Messages: []model.Message{
			{ID: 1, Role: "user", TurnID: "turn-1", Content: "远程空间的管理感觉不够优雅，先出三张交互方案图", SentAtMs: now - 140_000},
			{ID: 2, Role: "tool", Kind: "imageGeneration", Status: "completed", TurnID: "turn-1", ItemID: "ig-1",
				Content: "Image generation · completed\n/tmp/concept-1.png", Images: []string{img1}},
			{ID: 3, Role: "tool", Kind: "imageGeneration", Status: "completed", TurnID: "turn-1", ItemID: "ig-2",
				Content: "Image generation · completed\n/tmp/concept-2.png", Images: []string{img2}},
			{ID: 4, Role: "assistant", TurnID: "turn-1", Status: "completed",
				Content: "工作空间和 Agent 可以共用同一份配对电脑名单，但各自保留选择。下面第三张展示集中管理的方案。"},
			{ID: 5, Role: "tool", Kind: "imageGeneration", Status: "completed", TurnID: "turn-1", ItemID: "ig-3",
				Content: "Image generation · completed\n/tmp/concept-3.png", Images: []string{img3}},
			{ID: 6, Role: "assistant", TurnID: "turn-1", Status: "completed",
				Content: "更想按哪张图继续？图 1 切换最快，图 2 方便连续改名，图 3 可集中检查状态。"},
		},
	}

	save := func(name string, tt *ui.Tester) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		app, tt := testApp(t)
		tt.SetScale(2)
		tt.SetLocale("zh-Hans")
		app.Sidebar = false
		if theme.dark {
			app.Appearance = "dark"
		} else {
			app.Appearance = "light"
		}
		app.Refresh()
		c := app.C.(*controller.Controller)
		c.SetReady(true)
		c.SetThreads([]model.Thread{thread})
		c.SetActive(1)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			time.Sleep(10 * time.Millisecond)
		}
		tt.Advance(time.Second)
		save("desktop-generated-images-"+theme.name+".png", tt)
	}
}
