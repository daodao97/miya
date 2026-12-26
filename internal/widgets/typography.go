package widgets

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"miya/internal/prefs"
)

// Desktop type scale: fine-grained steps between 11px and 15px distinguish
// micro-metadata, filenames/hints, compact UI, panel headers, and adjustable
// conversation reading prose (defaulting to 13px).
const (
	TypeCaption float32 = 11
	TypeMeta    float32 = 12
	TypeUI      float32 = 13
	TypeTitle   float32 = 14
	TypeBody    float32 = prefs.DefaultMessageFontSize

	// ReadableContentWidth bounds desktop conversation measure while staying
	// wide enough for code blocks, diffs, and the composer bar.
	ReadableContentWidth float32 = 680
)

// DesktopMessageFontSizes lists the selectable desktop conversation body sizes.
var DesktopMessageFontSizes = []float32{13, 14, 15, 16}

// DesktopMessageFontSizeSignal holds the active desktop conversation body size
// so open windows and mounted message lists update immediately on change.
var DesktopMessageFontSizeSignal = ui.NewSignal(prefs.LoadMessageFontSize())

// DesktopMessageFontSize returns the normalized active desktop message size.
func DesktopMessageFontSize() float32 {
	return normalizeDesktopFontSize(DesktopMessageFontSizeSignal.Get())
}

// SetDesktopMessageFontSize validates, persists, and publishes the desktop
// conversation body font size.
func SetDesktopMessageFontSize(size float32) {
	norm := normalizeDesktopFontSize(size)
	prefs.SaveMessageFontSize(norm)
	DesktopMessageFontSizeSignal.Set(norm)
}

// SyncDesktopMessageFontSize reloads the persisted desktop message font size
// (used on startup or when prefs change on disk).
func SyncDesktopMessageFontSize() float32 {
	norm := prefs.LoadMessageFontSize()
	if DesktopMessageFontSizeSignal.Peek() != norm {
		DesktopMessageFontSizeSignal.Set(norm)
	}
	return norm
}

func normalizeDesktopFontSize(size float32) float32 {
	switch int(size + 0.5) {
	case 14:
		return 14
	case 15:
		return 15
	case 16:
		return 16
	default:
		return prefs.DefaultMessageFontSize
	}
}

// DesktopActivityFontSize keeps tool call summaries 1-2px more compact than
// conversation prose (12px at 13-14px body, 13px at 15-16px body).
func DesktopActivityFontSize(bodySize float32) float32 {
	if normalizeDesktopFontSize(bodySize) >= 15 {
		return 13
	}
	return 12
}

// DesktopComposerFontSize keeps the desktop composer matched to the user's
// chosen reading size (13px default, scaling up smoothly to 15px).
func DesktopComposerFontSize(bodySize float32) float32 {
	switch normalizeDesktopFontSize(bodySize) {
	case 14:
		return 14
	case 15, 16:
		return 15
	default:
		return 13
	}
}

// TabularNums aligns digits vertically in counters, timers, quotas, and diffs.
var TabularNums = s.FontFeatures("tnum")

// DisplayTitle styles large headings (>= 20px) with tighter line height,
// optical negative tracking, and balanced multi-line wrapping.
func DisplayTitle(size float32) s.Attr {
	return s.Of(
		s.FontSize(size),
		s.FontWeight(600),
		s.LineHeight(1.2),
		s.LetterSpacing(-0.02*size),
		s.Balance(true),
	)
}

// SectionTitle styles mid-sized headings (15-19px) with restrained tracking
// and balanced wrapping.
func SectionTitle(size float32) s.Attr {
	return s.Of(
		s.FontSize(size),
		s.FontWeight(600),
		s.LineHeight(1.3),
		s.LetterSpacing(-0.01*size),
		s.Balance(true),
	)
}

// EyebrowLabel adds subtle tracking to small section labels so compact headers
// remain legible without relying on divider lines.
func EyebrowLabel(size float32) s.Attr {
	return s.Of(
		s.FontSize(size),
		s.LetterSpacing(0.02*size),
	)
}

// ProseBody applies comfortable leading and orphan-avoiding line wrapping to
// multi-line prose and explanatory text.
func ProseBody(lineHeight float32) s.Attr {
	return s.Of(
		s.LineHeight(lineHeight),
		s.Pretty(true),
	)
}

// markdownHeadings enforces proximity ("inner tight, outer loose"): generous
// space above each heading separates sections, while tighter space below binds
// the heading to its following paragraph.
func markdownHeadings(h1, h2 float32, muted s.Color) [6]markdown.HeadingStyle {
	return [6]markdown.HeadingStyle{
		{Size: h1, Weight: 700, Top: 1.65, Bottom: 0.45},
		{Size: h2, Weight: 650, Top: 1.50, Bottom: 0.40},
		{Size: 1.12, Weight: 600, Top: 1.35, Bottom: 0.35},
		{Size: 1.00, Weight: 600, Top: 1.35, Bottom: 0.30},
		{Size: 0.94, Weight: 600, Top: 1.20, Bottom: 0.25},
		{Size: 0.90, Weight: 600, Color: muted, Top: 1.15, Bottom: 0.25},
	}
}

// DesktopMarkdownTheme returns Miya's desktop Markdown theme at the active
// user-selected message font size (defaulting to 13px).
func DesktopMarkdownTheme() *markdown.Theme {
	return DesktopMarkdownThemeFor(DesktopMessageFontSize())
}

// DesktopMarkdownThemeFor returns Miya's desktop Markdown theme tuned for the
// given body font size (13-16px): 1.6x leading, optically scaled inline code,
// asymmetric heading spacing, and surface-matched code blocks.
func DesktopMarkdownThemeFor(fontSize float32) *markdown.Theme {
	size := normalizeDesktopFontSize(fontSize)
	inlineCodeSize := float32(0.86)
	if size >= 15 {
		inlineCodeSize = 0.84
	} else if size >= 14 {
		inlineCodeSize = 0.85
	}
	return &markdown.Theme{
		FontSize:            size,
		CodeFont:            MonoFont,
		LineHeight:          1.6,
		CodeLineHeight:      1.5,
		Link:                LinkInk,
		Code:                CodeInk,
		CodeSize:            0.88,
		InlineCodeSize:      inlineCodeSize,
		InlineCodeMargin:    0.14,
		InlineCodePadding:   0.24,
		BlockSpacing:        0.8,
		ItemSpacing:         0.3,
		Headings:            markdownHeadings(1.55, 1.30, Muted),
		QuoteBarWidth:       2.5,
		CodeBlockBackground: CodeBg,
		CodeBlockBorder:     CodeBorder,
	}
}

// MobileMarkdownTheme returns Miya's mobile Markdown theme tuned for phone
// viewports: dynamic-type body size, airy CJK/Latin leading, compact headings,
// and optically balanced inline code.
func MobileMarkdownTheme(fontSize float32, link, muted, codeBg, codeBorder s.Color) *markdown.Theme {
	return &markdown.Theme{
		FontSize:            fontSize,
		CodeFont:            MonoFont,
		LineHeight:          1.58,
		CodeLineHeight:      1.5,
		Link:                link,
		CodeSize:            0.85,
		InlineCodeSize:      0.85,
		InlineCodeMargin:    0.14,
		InlineCodePadding:   0.24,
		BlockSpacing:        0.8,
		ItemSpacing:         0.3,
		Headings:            markdownHeadings(1.45, 1.25, muted),
		QuoteBarWidth:       2.5,
		CodeBlockBackground: codeBg,
		CodeBlockBorder:     codeBorder,
	}
}
