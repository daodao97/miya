package view

import (
	"strings"
	"unicode/utf8"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"miya/internal/appmodel"
	"miya/internal/chat/composer"
	"miya/internal/chat/model"
	"miya/internal/textutil"
	"miya/internal/widgets"
)

type MentionFont struct {
	Family     string
	Size       float32
	Weight     mygostyle.Weight
	LineHeight float32
}

func (f MentionFont) Style() mygostyle.Attr {
	var attrs []mygostyle.Attr
	if f.Family != "" {
		attrs = append(attrs, mygostyle.Font(f.Family))
	}
	if f.Size > 0 {
		attrs = append(attrs, mygostyle.FontSize(f.Size))
	}
	if f.Weight != 0 {
		attrs = append(attrs, mygostyle.FontWeight(f.Weight))
	}
	if f.LineHeight > 0 {
		attrs = append(attrs, mygostyle.LineHeight(f.LineHeight))
	}
	return mygostyle.Of(attrs...)
}

type ThreadMentionStyle struct {
	Font            MentionFont
	ink, background mygostyle.Color
}

var (
	mentionInk = mygostyle.LightDark(mygostyle.Hex("#4963b8"), mygostyle.Hex("#b1bfee"))
	mentionBg  = mygostyle.LightDark(mygostyle.Hex("#eef1fb"), mygostyle.Hex("#2d3448"))
)

func MentionStyle(size float32) ThreadMentionStyle {
	c := ui.Current()
	return ThreadMentionStyle{
		Font:       MentionFont{Family: c.Theme().Font, Size: size, LineHeight: 1.6},
		ink:        mentionInk,
		background: mentionBg,
	}
}

const (
	mentionChipAscentScale  = 1.04
	mentionChipDescentScale = 0.36
)

func (s ThreadMentionStyle) attachment(ref model.ThreadRef, title string) *richtext.Attachment {
	return s.tagAttachment(ref.URL(), title, "@ ")
}

func (s ThreadMentionStyle) tagAttachment(uri, title, prefix string) *richtext.Attachment {
	label := prefix + textutil.ClipRunes(strings.Join(strings.Fields(title), " "), 22)
	font := s.Font
	font.Size *= 0.94
	font.Weight = 500
	font.LineHeight = 0
	return s.chipAttachment(title, uri, label, font.Style(), 6, 5)
}

func (s ThreadMentionStyle) chipAttachment(name, uri, label string, attr mygostyle.Attr, padX, radius float32) *richtext.Attachment {
	size := s.Font.Size
	if size <= 0 {
		size = 13
	}
	layout := ui.ShapeText(label, attr, 0)
	ascent := size * mentionChipAscentScale
	descent := size * mentionChipDescentScale
	labelBaseline := layout.Height * 0.8
	if len(layout.Lines) > 0 {
		labelBaseline = layout.Lines[0].Baseline
	}
	// richtext positions an inline attachment with its bottom edge on the line
	// baseline (r.Y + r.H == line.Baseline) and uses Attachment.Height as its
	// ascent above the baseline. Anchoring the pill and shaped label to that
	// baseline keeps chips aligned with surrounding text without inflating the
	// line height.
	return &richtext.Attachment{
		Name: name, URL: uri, Width: layout.Width + padX*2, Height: ascent,
		Draw: func(p *ui.Painter, r ui.Rect) {
			baseline := r.Y + r.H
			pill := ui.Rect{X: r.X, Y: baseline - ascent, W: r.W, H: ascent + descent}
			p.Fill(pill, s.background, radius)
			p.Clip(pill, radius, func() { p.Text(layout, pill.X+padX, baseline-labelBaseline, s.ink) })
		},
	}
}

func InlineThreadText(raw string, _ bool, style ThreadMentionStyle, title func(model.ThreadRef) string) richtext.Text {
	var runs []richtext.Run
	end := 0
	for _, m := range model.Mentions(raw) {
		name := m.Part.TitleSnapshot
		var attachment *richtext.Attachment
		uri := ""
		if m.Part.Type == "thread_ref" {
			if name == "" && title != nil {
				name = title(*m.Part.Ref)
			}
			uri = m.Part.Ref.URL()
			attachment = style.attachment(*m.Part.Ref, name)
		} else {
			if name == "" {
				name = appmodel.AgentName(m.Part.Agent)
			}
			uri = model.AgentURL(m.Part.Agent)
			attachment = style.tagAttachment(uri, name, "# ")
		}
		runs = append(runs, richtext.Run{Text: raw[end:m.Start]}, richtext.Run{
			Text: string(richtext.ObjectReplacement), Attributes: richtext.Attributes{
				Tag: uri, Attachment: attachment,
			},
		})
		end = m.End
	}
	runs = append(runs, richtext.Run{Text: raw[end:]})
	return richtext.TextOf(richtext.Paragraph{Runs: runs})
}

func InlineThreadRaw(text richtext.Text) string {
	var out strings.Builder
	for _, run := range text.Runs(0, text.Len()) {
		if a := run.Attributes.Attachment; a != nil {
			if run.Attributes.Tag == ComposerCommandTag {
				out.WriteString(a.Name)
				continue
			}
			if ref, ok := model.ParseThreadURL(a.URL); ok {
				out.WriteString(model.ReferenceText(ref, a.Name))
				continue
			}
			if agent, ok := model.ParseAgentURL(a.URL); ok {
				out.WriteString(composer.AgentReferenceText(agent, a.Name))
				continue
			}
		}
		out.WriteString(run.Text)
	}
	return out.String()
}

func InlineThreadSpans(text richtext.Text, size float32) []ui.Span {
	var spans []ui.Span
	for _, run := range text.Runs(0, text.Len()) {
		a := run.Attributes
		attrs := []mygostyle.Attr{
			mygostyle.FontWeight(mygostyle.Weight(a.Weight)),
			mygostyle.Italic(a.Italic),
			mygostyle.Underline(a.Underline),
			mygostyle.Strikethrough(a.Strikethrough),
		}
		if a.Color.IsSet() {
			attrs = append(attrs, mygostyle.TextColor(a.Color))
		}
		if a.Code {
			attrs = append(attrs, mygostyle.Font(widgets.MonoFont))
		}
		span := ui.Span{Text: run.Text, Style: mygostyle.Of(attrs...)}
		if at := a.Attachment; at != nil {
			span.ObjectWidth, span.ObjectHeight, span.ObjectDescent = at.Width, at.Height, size*mentionChipDescentScale
		}
		spans = append(spans, span)
	}
	return spans
}

// A document stores each reference as one editable object. The wire prompt
// preserves the stable identity and title snapshot at its original position.
type InlineThreadInput struct {
	OnLongPress   func()
	OnPointer     func(ui.PointerEvent)
	OnKey         func(ui.Key, ui.Modifiers) bool
	EditMenu      func(*ui.Menu)
	Commands      []model.ComposerChoice
	Doc           *richtext.Document
	Raw, Owner    string
	Style         ThreadMentionStyle
	Title         func(model.ThreadRef) string
	anchor, caret int
	Moved         bool
	rev           *ui.Signal[uint64]
}

func (s *InlineThreadInput) sigRev() *ui.Signal[uint64] {
	if s.rev == nil {
		s.rev = ui.NewSignal[uint64](0)
	}
	return s.rev
}

func (s *InlineThreadInput) bump() {
	if s.rev != nil {
		s.rev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (s *InlineThreadInput) SetRaw(raw string) {
	if s.Doc != nil && raw == s.Raw && InlineThreadRaw(s.Doc.Text()) == raw {
		return
	}
	text := s.Text(raw)
	if s.Doc == nil {
		s.Doc = richtext.NewDocument(text)
	} else {
		// Keep completion in undo history and put the caret after its edit,
		// rather than moving it past the rest of a mid-sentence prompt.
		end := composer.ComposerEditEnd(s.Raw, raw)
		caret := 0
		for _, run := range text.Runs(0, text.Len()) {
			part := richtext.TextOf(richtext.Paragraph{Runs: []richtext.Run{run}})
			n := len(InlineThreadRaw(part))
			if end < n {
				if run.Attributes.Attachment != nil {
					if end > 0 {
						caret++
					}
				} else {
					caret += utf8.RuneCountInString(run.Text[:max(0, end)])
				}
				break
			}
			caret += utf8.RuneCountInString(run.Text)
			end -= n
		}
		s.Doc.Edit(func(e *richtext.Edit) { e.Replace(0, e.Text().Len(), text); e.Select(caret, caret) })
	}
	s.Raw = raw
	s.bump()
}

func (s *InlineThreadInput) Sync(raw string, changed func(string)) {
	if s.Doc == nil || raw != s.Raw {
		s.SetRaw(raw)
		return
	}
	if edited := InlineThreadRaw(s.Doc.Text()); edited != raw {
		s.Raw = edited
		s.bump()
		if changed != nil {
			changed(edited)
		}
	}
}

func (s *InlineThreadInput) insert(text string) {
	if s.Doc == nil {
		return
	}
	a, z := s.Doc.Selection()
	start, end := min(a, z), max(a, z)
	part := s.Text(text)
	caret := start + part.Len()
	s.Doc.Edit(func(e *richtext.Edit) { e.Replace(start, end, part); e.Select(caret, caret) })
	s.bump()
}

func (s *InlineThreadInput) InsertText(text string) string {
	s.insert(text)
	if s.Doc == nil {
		return ""
	}
	s.Raw = InlineThreadRaw(s.Doc.Text())
	return s.Raw
}
