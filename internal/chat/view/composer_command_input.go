package view

import (
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/richtext"

	"miya/internal/textutil"
	"miya/internal/widgets"
)

const ComposerCommandTag = "composer-command"

func (in *InlineThreadInput) Text(raw string) richtext.Text {
	text := InlineThreadText(raw, true, in.Style, in.Title)
	// A delimiter confirms the command. Partial names and paths stay editable.
	end := strings.IndexAny(raw, " \t\r\n")
	if end <= 1 || raw[0] != '/' {
		return text
	}
	for _, choice := range in.Commands {
		if raw[1:end] == choice.Name {
			return text.ReplaceString(0, utf8.RuneCountInString(raw[:end]), string(richtext.ObjectReplacement), richtext.Attributes{
				Tag: ComposerCommandTag, Attachment: in.Style.commandAttachment(raw[:end]),
			})
		}
	}
	return text
}

func (st ThreadMentionStyle) commandAttachment(name string) *richtext.Attachment {
	attr := s.Of(s.Font(widgets.MonoFont), s.FontSize(st.Font.Size*0.94), s.FontWeight(600))
	return st.chipAttachment(name, "", textutil.ClipRunes(name, 24), attr, 8, 6)
}

func (in *InlineThreadInput) CommandHint() string {
	if in.Doc == nil || in.Doc.Text().Len() == 0 {
		return ""
	}
	a := in.Doc.Text().AttributesAt(0)
	if a.Tag != ComposerCommandTag || a.Attachment == nil {
		return ""
	}
	name := strings.TrimPrefix(a.Attachment.Name, "/")
	for _, choice := range in.Commands {
		if choice.Name == name {
			return textutil.FirstNonEmpty(choice.ArgumentHint, choice.Detail)
		}
	}
	return ""
}
