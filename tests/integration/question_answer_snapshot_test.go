package integration

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/chat/model"
	"miya/internal/controller"
	"miya/internal/mobile"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
	"miya/internal/widgets"
	"miya/locales"
)

func sampleQuestionAnswerThread() model.Thread {
	now := time.Date(2026, 12, 29, 15, 50, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	return model.Thread{
		ID:            1,
		ServerID:      "qa-demo",
		Agent:         "antigravity",
		Title:         "问答记录展示",
		HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "帮我优化一下设置页面的布局和保存逻辑", SentAtMs: now},
			{ID: 2, Role: "assistant", Content: "修改前有几个细节想先和你确认一下：", TurnID: "t1", Status: "completed", SentAtMs: now + 1000},
			{
				ID:      3,
				Role:    "answer",
				Kind:    "questionAnswer",
				TurnID:  "t1",
				Status:  "completed",
				Content: "这次改动需要覆盖哪些平台？\nmacOS 桌面端, iOS 移动端",
				QuestionAnswer: &model.QuestionAnswerCard{
					Items: []model.QuestionAnswerItem{
						{
							Header:   "交互范围",
							Question: "这次改动需要覆盖哪些平台？",
							Answers:  []string{"macOS 桌面端", "iOS 移动端"},
						},
						{
							Question: "提交后是否保留问题原文？",
							Answers:  []string{"保留问题与所选答案"},
						},
						{
							Question: "额外备注（可选）",
							Answers:  nil,
						},
					},
				},
				SentAtMs:      now + 2000,
				CompletedAtMs: now + 2000,
			},
			{ID: 4, Role: "assistant", Content: "好的，我会同步适配 macOS 桌面端与 iOS 移动端，并在对话流中保留问题与你的选择。", TurnID: "t1", Status: "completed", SentAtMs: now + 3000},
			{
				ID:     5,
				Role:   "answer",
				Kind:   "questionAnswer",
				TurnID: "t1",
				Status: "completed",
				QuestionAnswer: &model.QuestionAnswerCard{
					Skipped: true,
					Items: []model.QuestionAnswerItem{
						{Question: "是否现在自动提交 Git？"},
					},
				},
				SentAtMs:      now + 4000,
				CompletedAtMs: now + 4000,
			},
		},
	}
}

func saveQuestionSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("MIYA_SNAPSHOT")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestQuestionAnswerCardRendersOnDesktopAndMobile(t *testing.T) {
	thread := sampleQuestionAnswerThread()
	useZH := os.Getenv("MIYA_SNAPSHOT") != ""
	wantAnswerTitle := "Your answers"
	wantSkipped := "Skipped"
	if useZH {
		wantAnswerTitle = locales.TextIn("zh-Hans", "Your answers")
		wantSkipped = locales.TextIn("zh-Hans", "Skipped")
	}

	for _, tc := range []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	} {
		t.Run("desktop-"+tc.name, func(t *testing.T) {
			app, tt := testApp(t)
			t.Cleanup(func() { widgets.ApplyDesktopPalette(false) })
			app.Sidebar = false
			if tc.dark {
				app.Appearance = "dark"
			} else {
				app.Appearance = "light"
			}
			c := app.C.(*controller.Controller)
			c.SetThreads([]model.Thread{thread})
			c.SetActive(thread.ID)
			app.Refresh()
			if useZH {
				tt.SetLocale("zh-Hans")
			}
			tt.SetDark(tc.dark)
			tt.SetScale(2)
			tt.Advance(200 * time.Millisecond)

			for _, want := range []string{wantAnswerTitle, "macOS 桌面端", "iOS 移动端", "保留问题与所选答案", "是否现在自动提交 Git？", wantSkipped} {
				if !tt.HasText(want) {
					t.Fatalf("desktop %s missing %q in %q", tc.name, want, tt.Texts())
				}
			}
			saveQuestionSnapshot(t, tt, "question-answer-desktop-"+tc.name)
		})

		t.Run("mobile-"+tc.name, func(t *testing.T) {
			t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
			m := mobile.NewMobileApp()
			m.Loaded, m.Link, m.Connected = true, "miya://test", true
			m.State = phoneproto.State{
				Projects: []model.ProjectSnapshot{{Name: "miya", Path: "/miya", Current: true, Threads: []model.Thread{thread}}},
				Agents: []phoneproto.AgentOptions{{
					Agent:   "antigravity",
					Current: remote.SendOptions{Model: "gemini-4-neon", Effort: "high", Policy: "on-request"},
				}},
			}
			m.Router().Transition = ui.PageNone
			m.OpenThread(thread)
			m.ShowThread(thread)

			tt := ui.NewTester(m.ViewRoot, 390, 844)
			defer tt.Close()
			if useZH {
				tt.SetLocale("zh-Hans")
			}
			tt.SetDark(tc.dark)
			tt.SetExtendIntoSafeArea(true)
			tt.SetInsets(59, 0, 34, 0)
			tt.SetScale(3)
			tt.Advance(200 * time.Millisecond)

			for _, want := range []string{wantAnswerTitle, "macOS 桌面端", "iOS 移动端", "保留问题与所选答案", "是否现在自动提交 Git？", wantSkipped} {
				if !tt.HasText(want) {
					t.Fatalf("mobile %s missing %q in %q", tc.name, want, tt.Texts())
				}
			}
			saveQuestionSnapshot(t, tt, "question-answer-mobile-"+tc.name)
		})
	}
}
