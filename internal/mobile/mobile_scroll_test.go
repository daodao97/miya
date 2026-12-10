package mobile

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"miya/internal/agent/catalog"
	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	"miya/internal/remote"
)

func TestMobileLongTokenRowMeasurement(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	m := NewMobileApp()
	m.Loaded, m.Link, m.Connected = true, "miya://test", true
	m.Router().Transition = ui.PageNone

	// Message 1: long unbreakable inline code + bullet list + fenced code block + table + blockquote
	msg1 := strings.Join([]string{
		"以下是验证摘要：",
		"",
		"- 令牌：`very_long_unbreakable_identifier_without_spaces_or_slashes_1234567890_abcdefghij`",
		"- 链接：https://example.com/very_long_unbreakable_url_segment_1234567890_abcdefghijklmnopqrstuvwxyz",
		"- 第一行很长的中文说明文字用于验证换行后实际渲染高度与虚拟列表测量高度是否一致，确保不会发生任何重叠或底部截断。",
		"",
		"```sh",
		"codesign --verify --deep --strict /Users/daodao/work/github/miya/build/ios/Miya.app --extra-very-long-flag-without-wrapping-1234567890",
		"```",
		"",
		"| ColumnOneLongHeader | ColumnTwoLongHeader | ColumnThreeLongHeader |",
		"| --- | --- | --- |",
		"| very_long_table_cell_value_1234567890 | another_long_cell_value_abcdef | third_column_value |",
		"",
		"> 引用块中的超长标识：`blockquote_super_long_unbreakable_token_1234567890_abcdef` 以及需要换行的多行中文内容用于测试高度计算。",
		"",
		"- 尾部标记：MSG1_END_MARKER",
	}, "\n")

	msg2 := strings.Join([]string{
		"第二条回复：",
		"",
		"- 令牌：`another_very_long_unbreakable_identifier_without_spaces_or_slashes_9876543210_xyz`",
		"- 第一行很长的中文说明文字用于验证换行后实际渲染高度与虚拟列表测量高度是否一致，确保不会发生任何重叠或底部截断。",
		"- 第二行很长的中文说明文字用于验证换行后实际渲染高度与虚拟列表测量高度是否一致，确保不会发生任何重叠或底部截断。",
		"- 第三行很长的中文说明文字用于验证换行后实际渲染高度与虚拟列表测量高度是否一致，确保不会发生任何重叠或底部截断。",
		"- 第四行很长的中文说明文字用于验证换行后实际渲染高度与虚拟列表测量高度是否一致，确保不会发生任何重叠或底部截断。",
		"- 最终尾行：FINAL_LINE_MARKER_XYZ",
	}, "\n")

	thread := model.Thread{
		ID:            1,
		ServerID:      "sess-1",
		Title:         "test",
		Agent:         catalog.Antigravity,
		ProfileID:     "agy1",
		HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "hi"},
			{ID: 2, Role: "assistant", TurnID: "t1", Kind: "agentMessage", Content: msg1, Status: "completed"},
			{ID: 3, Role: "user", Content: "user_super_long_unbreakable_token_1234567890_abcdefghij\nNEXT_USER_MARKER", Images: []string{"a.png", "b.png", "c.png"}},
			{ID: 4, Role: "assistant", TurnID: "t2", Kind: "agentMessage", Content: msg2, Status: "completed"},
		},
	}

	m.State = phoneproto.State{
		Agent: catalog.Antigravity,
		Projects: []model.ProjectSnapshot{{
			Name:    "miya",
			Path:    "/tmp/miya",
			Current: true,
			Threads: []model.Thread{thread},
		}},
		Agents: []phoneproto.AgentOptions{{
			Agent:   catalog.Antigravity,
			Current: remote.SendOptions{Policy: "on-request", Model: "gemini-4-neon", Effort: "high"},
			Models: []phoneproto.ModelOption{
				{Value: "gemini-4-neon", Label: "Gemini 4 Neon", Efforts: []string{"low", "medium", "high"}},
			},
		}},
	}
	m.Open = thread.ID
	m.Viewer.SetThreads([]model.Thread{thread})
	m.Viewer.ViewSelectThread(thread)
	m.Router().Replace("/thread")
	m.Refresh()

	tt := ui.NewTester(func() {
		m.ViewRoot()
	}, 390, 844)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	checkLayout := func(stage string, atBottom bool) {
		t.Helper()
		var msg1EndBottom, msg3Top, msg3Bottom, msg4Top, finalBottom, footerTop, composerTop float64
		for _, node := range tt.Access().Nodes {
			if strings.Contains(node.Label, "MSG1_END_MARKER") {
				if node.Bounds.Y+node.Bounds.H > msg1EndBottom {
					msg1EndBottom = node.Bounds.Y + node.Bounds.H
				}
			}
			if strings.Contains(node.Label, "NEXT_USER_MARKER") {
				if msg3Top == 0 || node.Bounds.Y < msg3Top {
					msg3Top = node.Bounds.Y
				}
				if node.Bounds.Y+node.Bounds.H > msg3Bottom {
					msg3Bottom = node.Bounds.Y + node.Bounds.H
				}
			}
			if node.Label == "第二条回复：" {
				if msg4Top == 0 || node.Bounds.Y < msg4Top {
					msg4Top = node.Bounds.Y
				}
			}
			if strings.Contains(node.Label, "FINAL_LINE_MARKER_XYZ") {
				if node.Bounds.Y+node.Bounds.H > finalBottom {
					finalBottom = node.Bounds.Y + node.Bounds.H
				}
			}
			if node.Label == "Copy response" && node.Bounds.Y > 650 {
				if footerTop == 0 || node.Bounds.Y < footerTop {
					footerTop = node.Bounds.Y
				}
			}
			if node.Label == "Model settings" {
				composerTop = node.Bounds.Y
			}
		}
		if msg1EndBottom != 0 && msg3Top != 0 && msg1EndBottom > msg3Top {
			t.Errorf("[%s] OVERLAP msg1->msg3! msg1EndBottom=%.1f > msg3Top=%.1f", stage, msg1EndBottom, msg3Top)
		}
		if msg3Bottom != 0 && msg4Top != 0 && msg3Bottom > msg4Top {
			t.Errorf("[%s] OVERLAP msg3->msg4! msg3Bottom=%.1f > msg4Top=%.1f", stage, msg3Bottom, msg4Top)
		}
		if atBottom {
			if finalBottom == 0 {
				t.Errorf("[%s] FINAL_LINE_MARKER_XYZ not visible", stage)
			}
			limit := composerTop
			if footerTop > 0 && footerTop < limit {
				limit = footerTop
			}
			if limit > 0 && finalBottom > limit {
				t.Errorf("[%s] OBSCURED! finalBottom=%.1f > overlayTop=%.1f", stage, finalBottom, limit)
			}
		}
	}

	checkLayout("initial", true)

	// Scroll up to check msg1->msg3 overlap when msg1 is in view
	tt.Wheel(ui.Point{X: 195, Y: 300}, 0, -450, false, 0)
	tt.Frame()
	tt.Advance(time.Second)
	checkLayout("scrolled-up", false)

	// Scroll all the way back down to bottom
	tt.Wheel(ui.Point{X: 195, Y: 300}, 0, 900, false, 0)
	tt.Frame()
	tt.Advance(time.Second)
	checkLayout("scrolled-down", true)
}
