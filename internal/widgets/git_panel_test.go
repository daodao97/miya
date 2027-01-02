package widgets

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	projectgit "miya/internal/project/git"
)

func TestGitChangesVirtualizesLargeFileLists(t *testing.T) {
	const total = 2000
	files := make([]projectgit.ChangedFile, total)
	for i := range files {
		files[i] = projectgit.ChangedFile{
			Path:    fmt.Sprintf("pkg/dir%02d/file_%04d.go", i%20, i),
			Added:   i%15 + 1,
			Deleted: i % 5,
		}
	}

	for _, tc := range []struct {
		name  string
		touch bool
		w, h  float32
	}{
		{name: "desktop", touch: false, w: 760, h: 740},
		{name: "touch", touch: true, w: 390, h: 740},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &GitChangesState{ListScroll: ui.NewScrollState()}
			state.SetSnapshot(projectgit.DiffSnapshot{
				Source: projectgit.SourceUncommitted,
				Files:  files,
				Added:  total * 4,
			})
			state.SelectFile(0)
			state.SetSides("old\n", "new\n")

			selectedIdx := 0
			tt := ui.NewTester(func() {
				GitChanges(state, tc.touch, func() {}, func(i int) {
					selectedIdx = i
					state.SelectFile(i)
					state.SetSides("old\n", fmt.Sprintf("new %d\n", i))
				})
			}, tc.w, tc.h)
			defer tt.Close()
			tt.Frame()

			// Selecting another file must not rebuild all 2,000 list rows.
			state.SelectFile(1)
			state.SetSides("old\n", "new 1\n")
			tt.Frame()
			made := 0
			for _, r := range tt.Remakes() {
				made += r.Made
			}
			if made > 350 {
				t.Fatalf("%s SelectFile rebuilt %d nodes for %d files (expected bounded O(viewport) nodes)", tc.name, made, total)
			}

			// Clicking a visible row invokes openFile and updates selection.
			if err := tt.Click(files[2].Path); err != nil {
				t.Fatalf("clicking visible changed file failed: %v", err)
			}
			tt.Frame()
			if selectedIdx != 2 || state.Path != files[2].Path {
				t.Fatalf("selectedIdx=%d path=%q want 2 / %q", selectedIdx, state.Path, files[2].Path)
			}
		})
	}
}

func TestGitChangesInlineReviewCommentsSendToChat(t *testing.T) {
	var sent string
	state := &GitChangesState{
		ListScroll:   ui.NewScrollState(),
		OnSendReview: func(prompt string) { sent = prompt },
	}
	state.SetSnapshot(projectgit.DiffSnapshot{
		Source: projectgit.SourceUncommitted,
		Files: []projectgit.ChangedFile{
			{Path: "internal/api/handler.go", Added: 3, Deleted: 1},
			{Path: "internal/api/store.go", Added: 2},
		},
		Added: 5, Deleted: 1,
	})
	state.SelectFile(0)
	state.SetSides("func old() {}\n", "func handle() {\n\treturn nil\n}\n")

	if !state.View.LineSelection || state.View.OnGutterButton == nil {
		t.Fatal("review-enabled diff view did not enable line selection and gutter comment button")
	}
	state.StartComment(editor.DiffLineRange{Side: editor.DiffNew, Start: 0, End: 1})
	if len(state.View.Annotations) != 1 || len(state.View.ScrollMarks) != 1 {
		t.Fatalf("expected open draft annotation and scroll mark, got anns=%d marks=%d", len(state.View.Annotations), len(state.View.ScrollMarks))
	}
	if !state.AddComment("Check nil error before returning") {
		t.Fatal("AddComment returned false")
	}
	if len(state.Comments) != 1 || len(state.View.Annotations) != 1 {
		t.Fatalf("expected 1 saved comment annotation, got comments=%d anns=%d", len(state.Comments), len(state.View.Annotations))
	}

	if snapDir := os.Getenv("MIYA_SNAPSHOT"); snapDir != "" {
		_ = os.MkdirAll(snapDir, 0o755)
		for _, dark := range []bool{false, true} {
			snap := ui.NewTester(func() {
				ui.Current().SetTheme(ApplyDesktopPalette(dark))
				GitChanges(state, false, func() {}, func(int) {})
			}, 760, 700)
			snap.SetDark(dark)
			snap.Frame()
			name := "git-review-light.png"
			if dark {
				name = "git-review-dark.png"
			}
			if f, err := os.Create(filepath.Join(snapDir, name)); err == nil {
				_ = png.Encode(f, snap.Image())
				_ = f.Close()
			}
			snap.Close()
		}
		ApplyDesktopPalette(false)
	}
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(ApplyDesktopPalette(false))
		GitChanges(state, false, func() {}, func(int) {})
	}, 760, 700)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("1 review comment") {
		t.Fatalf("missing review tray count: %q", tt.Texts())
	}
	if err := tt.Click("Send to chat"); err != nil {
		t.Fatalf("failed clicking Send to chat: %v", err)
	}
	if len(state.Comments) != 0 {
		t.Fatalf("Send to chat did not clear staged comments: %+v", state.Comments)
	}
	if !strings.Contains(sent, "@internal/api/handler.go (L1–L2)") || !strings.Contains(sent, "Check nil error before returning") {
		t.Fatalf("unexpected formatted review prompt:\n%s", sent)
	}
}

func TestGitDiffToolbarControlsAndPersistence(t *testing.T) {
	state := &GitChangesState{ListScroll: ui.NewScrollState()}
	oldText := strings.Join([]string{
		"package demo",
		"",
		"func a() int {",
		"\treturn 1",
		"}",
		"",
		"func keep1() {}",
		"func keep2() {}",
		"func keep3() {}",
		"func keep4() {}",
		"func keep5() {}",
		"func keep6() {}",
		"func keep7() {}",
		"func keep8() {}",
		"",
		"func b() int {",
		"\treturn 2",
		"}",
	}, "\n") + "\n"
	newText := strings.Join([]string{
		"package demo",
		"",
		"func a() int {",
		"\treturn 10",
		"}",
		"",
		"func keep1() {}",
		"func keep2() {}",
		"func keep3() {}",
		"func keep4() {}",
		"func keep5() {}",
		"func keep6() {}",
		"func keep7() {}",
		"func keep8() {}",
		"",
		"func b() int {",
		"\treturn 20",
		"}",
	}, "\n") + "\n"

	state.SetSnapshot(projectgit.DiffSnapshot{
		Source: projectgit.SourceUncommitted,
		Files: []projectgit.ChangedFile{
			{Path: "internal/demo/calc.go", Added: 2, Deleted: 2},
			{Path: "internal/demo/other.go", Added: 1, Deleted: 0},
		},
		Added: 3, Deleted: 2,
	})
	state.SelectFile(0)
	state.SetSides(oldText, newText)

	if len(state.View.Hunks()) != 2 {
		t.Fatalf("expected 2 hunks, got %d", len(state.View.Hunks()))
	}
	if !state.StepHunk(1) || state.lastHunk != 0 {
		t.Fatalf("first StepHunk(1) got lastHunk=%d, want 0", state.lastHunk)
	}
	if !state.StepHunk(1) || state.lastHunk != 1 {
		t.Fatalf("second StepHunk(1) got lastHunk=%d, want 1", state.lastHunk)
	}
	if !state.StepHunk(1) || state.lastHunk != 0 {
		t.Fatalf("wrap StepHunk(1) got lastHunk=%d, want 0", state.lastHunk)
	}

	state.ToggleLayout()
	if !state.SplitLayout || state.View.Layout != editor.DiffSplit {
		t.Fatalf("ToggleLayout failed: SplitLayout=%v layout=%v", state.SplitLayout, state.View.Layout)
	}
	state.ToggleIgnoreWhitespace()
	if !state.IgnoreWhitespace || !state.View.IgnoreWhitespace {
		t.Fatalf("ToggleIgnoreWhitespace failed: state=%v view=%v", state.IgnoreWhitespace, state.View.IgnoreWhitespace)
	}
	state.ToggleExpandAll()
	if !state.View.Expanded() {
		t.Fatal("ToggleExpandAll did not expand unchanged context")
	}
	state.ToggleExpandAll()
	if state.View.Expanded() {
		t.Fatal("second ToggleExpandAll did not collapse unchanged context")
	}

	// Switching to another file preserves SplitLayout and IgnoreWhitespace.
	state.SelectFile(1)
	state.SetSides(oldText, newText)
	if state.View.Layout != editor.DiffSplit || !state.View.IgnoreWhitespace {
		t.Fatalf("preferences did not persist across file switch: layout=%v ignoreWS=%v", state.View.Layout, state.View.IgnoreWhitespace)
	}

	if snapDir := os.Getenv("MIYA_SNAPSHOT"); snapDir != "" {
		_ = os.MkdirAll(snapDir, 0o755)
		for _, dark := range []bool{false, true} {
			snap := ui.NewTester(func() {
				ui.Current().SetTheme(ApplyDesktopPalette(dark))
				GitChanges(state, false, func() {}, func(int) {})
			}, 860, 640)
			snap.SetDark(dark)
			snap.Frame()
			name := "git-split-toolbar-light.png"
			if dark {
				name = "git-split-toolbar-dark.png"
			}
			if f, err := os.Create(filepath.Join(snapDir, name)); err == nil {
				_ = png.Encode(f, snap.Image())
				_ = f.Close()
			}
			snap.Close()
		}
		ApplyDesktopPalette(false)
	}
}

func TestGitDiffDirectManipulationRevertEditSaveAndStage(t *testing.T) {
	var savedPath, savedText string
	var stagedPath string
	var stagedUnstage bool
	state := &GitChangesState{
		ListScroll: ui.NewScrollState(),
		OnSaveFile: func(rel, text string) {
			savedPath, savedText = rel, text
		},
		OnStageFile: func(rel string, unstage bool) {
			stagedPath, stagedUnstage = rel, unstage
		},
	}
	oldText := "package demo\n\nfunc a() int {\n\treturn 1\n}\n"
	newText := "package demo\n\nfunc a() int {\n\treturn 99\n}\n"
	state.SetSnapshot(projectgit.DiffSnapshot{
		Source: projectgit.SourceUncommitted,
		Files:  []projectgit.ChangedFile{{Path: "demo.go", Added: 1, Deleted: 1}},
		Added:  1, Deleted: 1,
	})
	state.SelectFile(0)
	state.SetSides(oldText, newText)

	if state.View.RenderHunkActions == nil {
		t.Fatal("working-tree diff did not wire RenderHunkActions for per-hunk revert")
	}
	// Toggle inline edit on.
	state.ToggleEditable()
	if !state.Editable || !state.View.Editable {
		t.Fatalf("ToggleEditable failed: state=%v view=%v", state.Editable, state.View.Editable)
	}
	// Revert hunk 0 -> New matches Old and buffer becomes modified.
	state.View.Revert(0)
	if !state.View.New.Modified() || state.View.New.String() != oldText {
		t.Fatalf("Revert(0) did not restore old hunk: modified=%v got=%q", state.View.New.Modified(), state.View.New.String())
	}
	// SaveCurrent invokes OnSaveFile with reverted text.
	state.SaveCurrent()
	if savedPath != "demo.go" || savedText != oldText {
		t.Fatalf("SaveCurrent got (%q, %q), want (demo.go, %q)", savedPath, savedText, oldText)
	}

	// Render and click Stage button.
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(ApplyDesktopPalette(false))
		GitChanges(state, false, func() {}, func(int) {})
	}, 780, 620)
	defer tt.Close()
	tt.Frame()
	if !tt.HasText("Save") || !tt.HasText("Stage") {
		t.Fatalf("diff toolbar missing Save/Stage actions: %q", tt.Texts())
	}
	if err := tt.Click("Stage"); err != nil {
		t.Fatalf("failed clicking Stage: %v", err)
	}
	if stagedPath != "demo.go" || stagedUnstage {
		t.Fatalf("Stage callback got (%q, unstage=%v), want (demo.go, false)", stagedPath, stagedUnstage)
	}
}
