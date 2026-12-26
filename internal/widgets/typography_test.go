package widgets

import (
	"testing"

	s "github.com/egoist/mygo/style"

	"miya/internal/prefs"
)

func TestTypographyThemesAndScale(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	prev := DesktopMessageFontSizeSignal.Peek()
	t.Cleanup(func() { DesktopMessageFontSizeSignal.Set(prev) })
	SyncDesktopMessageFontSize()

	if !(TypeCaption < TypeMeta && TypeMeta < TypeUI && TypeUI < TypeTitle) {
		t.Fatalf("desktop UI type scale must be strictly ascending: %v %v %v %v",
			TypeCaption, TypeMeta, TypeUI, TypeTitle)
	}
	if got := prefs.LoadMessageFontSize(); got != 13 {
		t.Fatalf("default persisted message font size = %v, want 13", got)
	}

	desktop := DesktopMarkdownTheme()
	if desktop.FontSize != 13 {
		t.Fatalf("default desktop markdown FontSize = %v, want 13", desktop.FontSize)
	}
	if desktop.LineHeight < 1.55 || desktop.LineHeight > 1.7 {
		t.Fatalf("desktop markdown LineHeight = %v, expected comfortable reading range [1.55, 1.7]", desktop.LineHeight)
	}
	if desktop.CodeFont == "" {
		t.Fatal("desktop markdown CodeFont must be set")
	}
	if desktop.InlineCodeSize <= 0 || desktop.InlineCodeSize >= 0.9 {
		t.Fatalf("desktop InlineCodeSize = %v, want optical downscale in (0, 0.9)", desktop.InlineCodeSize)
	}
	if desktop.InlineCodePadding <= 0 || desktop.InlineCodeMargin <= 0 {
		t.Fatalf("desktop inline code padding/margin must be positive, got pad=%v margin=%v",
			desktop.InlineCodePadding, desktop.InlineCodeMargin)
	}
	for i, h := range desktop.Headings {
		if h.Top <= h.Bottom*2 {
			t.Fatalf("desktop H%d spacing must be asymmetric (top >> bottom): top=%v bottom=%v", i+1, h.Top, h.Bottom)
		}
	}

	for _, tc := range []struct {
		in, wantBody, wantAct, wantComposer float32
	}{
		{0, 13, 12, 13},
		{13, 13, 12, 13},
		{14, 14, 12, 14},
		{15, 15, 13, 15},
		{16, 16, 13, 15},
		{99, 13, 12, 13},
	} {
		th := DesktopMarkdownThemeFor(tc.in)
		if th.FontSize != tc.wantBody {
			t.Fatalf("DesktopMarkdownThemeFor(%v).FontSize = %v, want %v", tc.in, th.FontSize, tc.wantBody)
		}
		if got := DesktopActivityFontSize(tc.in); got != tc.wantAct {
			t.Fatalf("DesktopActivityFontSize(%v) = %v, want %v", tc.in, got, tc.wantAct)
		}
		if got := DesktopComposerFontSize(tc.in); got != tc.wantComposer {
			t.Fatalf("DesktopComposerFontSize(%v) = %v, want %v", tc.in, got, tc.wantComposer)
		}
	}

	SetDesktopMessageFontSize(15)
	if got := DesktopMessageFontSize(); got != 15 {
		t.Fatalf("after SetDesktopMessageFontSize(15), got %v", got)
	}
	if got := prefs.LoadMessageFontSize(); got != 15 {
		t.Fatalf("persisted message font size = %v, want 15", got)
	}
	SetDesktopMessageFontSize(13)
	if got := SyncDesktopMessageFontSize(); got != 13 {
		t.Fatalf("after resetting to default 13, SyncDesktopMessageFontSize = %v", got)
	}

	mobile := MobileMarkdownTheme(16, s.Hex("#007aff"), s.Hex("#8e8e93"), s.Hex("#f2f2f7"), s.Hex("#e5e5ea"))
	if mobile.FontSize != 16 {
		t.Fatalf("mobile markdown FontSize = %v, want 16", mobile.FontSize)
	}
	if mobile.LineHeight < 1.55 {
		t.Fatalf("mobile markdown LineHeight = %v, want >= 1.55", mobile.LineHeight)
	}
	if mobile.Headings[0].Size >= desktop.Headings[0].Size {
		t.Fatalf("mobile H1 (%v) should be more compact than desktop H1 (%v)", mobile.Headings[0].Size, desktop.Headings[0].Size)
	}
	for i, h := range mobile.Headings {
		if h.Top <= h.Bottom*2 {
			t.Fatalf("mobile H%d spacing must be asymmetric (top >> bottom): top=%v bottom=%v", i+1, h.Top, h.Bottom)
		}
	}
}

func TestTypographyStyleHelpers(t *testing.T) {
	disp := s.Resolve(DisplayTitle(28))
	if !disp.Balance() {
		t.Fatal("DisplayTitle should enable balanced wrapping")
	}
	if disp.LetterSpacing() >= 0 {
		t.Fatalf("DisplayTitle should tighten tracking, got %v", disp.LetterSpacing())
	}
	if disp.LineHeight() <= 1 || disp.LineHeight() > 1.3 {
		t.Fatalf("DisplayTitle line height should be tight, got %v", disp.LineHeight())
	}

	sec := s.Resolve(SectionTitle(16))
	if !sec.Balance() || sec.LetterSpacing() >= 0 {
		t.Fatalf("SectionTitle should balance and slightly tighten tracking: balance=%v ls=%v", sec.Balance(), sec.LetterSpacing())
	}

	eyebrow := s.Resolve(EyebrowLabel(11))
	if eyebrow.LetterSpacing() <= 0 {
		t.Fatalf("EyebrowLabel should open tracking slightly for small labels, got %v", eyebrow.LetterSpacing())
	}

	prose := s.Resolve(ProseBody(1.55))
	if !prose.Pretty() || prose.LineHeight() != 1.55 {
		t.Fatalf("ProseBody should enable Pretty and set LineHeight: pretty=%v lh=%v", prose.Pretty(), prose.LineHeight())
	}
}
