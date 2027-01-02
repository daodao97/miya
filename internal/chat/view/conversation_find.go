package view

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"miya/internal/chat/model"
	msgfmt "miya/internal/chat/presentation"
	"miya/internal/widgets"
)

type conversationFind struct {
	threadID int
	open     *ui.Signal[bool]
	query    *ui.Signal[string]
	current  *ui.Signal[int]
	input    *ui.TextInputElement
	active   *ui.Signal[findMatch]
	reveal   bool
}

type findMatch struct {
	row                         int
	key                         any
	block, codeLine, start, end int // Markdown block and rune range in its displayed text
}

func (app *View) Finding() bool {
	return app.find != nil && app.find.open.Peek()
}

func (app *View) FindInConversation() {
	if f := app.find; f != nil {
		if f.open.Peek() && f.input != nil {
			f.input.SetTextSelection(0, math.MaxInt).Focus()
		} else {
			f.open.Set(true)
		}
	}
}

// FindQueryInThread opens the in-conversation find bar pre-filled with q for
// threadID, scrolling to and highlighting the match as soon as its history is
// loaded (even if the conversation was previously unloaded on disk).
func (app *View) FindQueryInThread(threadID int, q string) {
	q = strings.TrimSpace(q)
	if threadID == 0 || q == "" {
		return
	}
	if f := app.find; f != nil && f.threadID == threadID && f.query != nil {
		app.pendingFindThread, app.pendingFindQuery = 0, ""
		f.query.Set(q)
		if f.current != nil {
			f.current.Set(0)
		}
		f.open.Set(true)
		return
	}
	app.pendingFindThread = threadID
	app.pendingFindQuery = q
}

func (app *View) conversationFindBar(rows *ListHandle, groups func() []msgfmt.MessageGroup) {
	tid := ui.Untrack(func() int { return app.C.ViewThread().ID })
	initOpen := false
	initQuery := ""
	if tid != 0 && app.pendingFindThread == tid && app.pendingFindQuery != "" {
		initOpen = true
		initQuery = app.pendingFindQuery
		app.pendingFindThread, app.pendingFindQuery = 0, ""
	}
	query := ui.NewSignal(initQuery)
	current := ui.NewSignal(0)
	f := &conversationFind{threadID: tid, open: ui.NewSignal(initOpen), query: query, current: current}
	app.find = f
	ui.OnCleanup(func() {
		if app.find == f {
			app.find = nil
		}
	})
	// Only collect the displayed text when the conversation changes. Typing
	// another character need only look through the same blocks again.
	searching := ui.NewMemo(func() bool { return f.open.Get() && query.Get() != "" })
	var index []findMessage
	messages := ui.NewMemoFunc(func() []findMessage {
		if !searching.Get() {
			index = nil
			return nil
		}
		index = app.findMessages(index, groups())
		return index
	}, nil)
	matches := ui.NewMemoFunc(func() []findMatch {
		return findMatches(messages.Get(), strings.ToLower(query.Get()))
	}, nil)
	f.active = ui.NewSignalFunc(findMatch{}, nil)
	visit := func(hit findMatch) {
		f.reveal = hit.key != nil
		if f.reveal {
			first, last := rows.Visible()
			if hit.row < first || hit.row >= last {
				rows.ScrollTo(hit.row, s.Center)
			}
		}
		f.active.Set(hit)
	}
	ui.Watch(func() findMatch {
		hits := matches.Get()
		if len(hits) == 0 {
			return findMatch{}
		}
		return hits[min(current.Get(), len(hits)-1)]
	}, func(hit, _ findMatch) { visit(hit) })
	ui.Show(f.open, func() {
		c := ui.Current()
		closeFind := func() {
			f.open.Set(false)
			app.OnCloseFind()
		}
		step := func(delta int) {
			hits := matches.Peek()
			if n := len(hits); n == 1 {
				// Let the user scroll away and return to the only match.
				visit(hits[0])
			} else if n > 1 {
				current.Set((min(current.Peek(), n-1) + delta + n) % n)
			}
		}
		ui.Shortcut(ui.Cmd, ui.KeyG, func() { step(1) })
		ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyG, func() { step(-1) })
		ui.Shortcut(0, ui.KeyEscape, closeFind)

		label := tr("Find in conversation")
		bar := ui.Row().Key("conversation-find").Role(ui.RoleToolbar).Label(label).
			Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(5, 12), s.Align(s.Center), s.Gap(4), s.BorderWidth(0, 0, 1, 0), s.BorderColor(widgets.Line))
		bar.Children(func() {
			widgets.Icon("search", 15, widgets.Muted)
			in := ui.TextInputBase(query).Placeholder(label)
			f.input = in
			ui.OnCleanup(func() { f.input = nil })
			in.Key("find-query").Label(label).Style(s.Grow(1), s.MinWidth(0), s.PaddingX(4), s.FontSize(13))
			in.OnChange(func() { current.Set(0) })
			in.OnSubmit(func() {
				if c.Modifiers()&ui.Shift != 0 {
					step(-1)
				} else {
					step(1)
				}
			})
			in.SetTextSelection(0, math.MaxInt).Focus()
			ui.Text(func() string {
				if query.Get() == "" {
					return ""
				}
				n := len(matches.Get())
				return fmt.Sprintf("%d / %d", min(current.Get()+1, n), n)
			}).Role(ui.RoleStatus).Style(s.FontFeatures("tnum"), s.FontSize(12), s.TextColor(widgets.Muted), s.NoShrink(true), s.Margin(0, 6))
			for _, dir := range []struct {
				label string
				delta int
			}{{tr("Previous match"), -1}, {tr("Next match"), 1}} {
				b := widgets.Quiet().Label(dir.label).Tooltip(dir.label).KeepFocus().Style(s.Width(28), s.Height(28), s.Padding(0), s.Justify(s.Center), s.Disabled(s.Opacity(.4)))
				b.Disabled(func() bool { return len(matches.Get()) == 0 }).OnClick(func() { step(dir.delta) })
				b.Children(func() { widgets.Turn(widgets.Icon("chevron-down", 16, widgets.Ink), dir.delta < 0, 180) })
			}
			widgets.ToolButton("x", tr("Close search")).Style(s.Width(28), s.Height(28)).OnClick(closeFind)
		})
	})
}

// The virtual list mounts only a small part of the history. Reuse parsed
// blocks across revisions, especially when just the streaming tail changes.
type findMessage struct {
	key    any
	row    int
	source string
	blocks []findBlock
}

func (app *View) findMessages(previous []findMessage, groups []msgfmt.MessageGroup) []findMessage {
	var target string
	if app.translatable() {
		_ = app.sigTranslateRev().Get()
		target = widgets.TranslationTarget().Tag
	}
	messages := previous[:0]
	for row, g := range groups {
		for _, m := range g.Messages {
			if m.Role != "assistant" && !(g.User && m.Role == "user") {
				continue
			}
			src := msgfmt.Message(m).Content
			if m.Role == "user" {
				if len(msgfmt.DelegationResults(m)) > 0 || msgfmt.MessageSourceOf(m) != nil && !app.isOpen(m.ID) {
					continue
				}
				src, _ = model.SplitReferenceContext(msgfmt.WithoutBotIntro(src))
			}
			src = stripImagePlaceholders(src)
			if m.Role == "assistant" && target != "" {
				if t := app.translations[target+"\x00"+src]; t != nil && t.shown && t.text != "" {
					src = t.text
				}
			}
			msg := findMessage{key: msgfmt.MessageViewKey(m), row: row, source: src}
			if i := len(messages); i < len(previous) && previous[i].source == src {
				msg.blocks = previous[i].blocks
			} else {
				msg.blocks = findBlocks(src)
			}
			messages = append(messages, msg)
		}
	}
	if len(messages) < len(previous) {
		clear(previous[len(messages):])
	}
	return messages
}

func findMatches(messages []findMessage, query string) []findMatch {
	if query == "" {
		return nil
	}
	length := utf8.RuneCountInString(query)
	var hits []findMatch
	for _, msg := range messages {
		for block, b := range msg.blocks {
			text, offset := b.text, 0
			for {
				before, after, found := strings.Cut(text, query)
				if !found {
					break
				}
				start := offset + utf8.RuneCountInString(before)
				offset = start + length
				hits = append(hits, findMatch{msg.row, msg.key, block, b.codeLine, start, offset})
				text = after
			}
		}
	}
	return hits
}

type findBlock struct {
	text     string
	codeLine int
}

func findBlocks(source string) []findBlock {
	doc := parser.Parse(source)
	blocks := make([]findBlock, doc.Len())
	line, pos := 1, 0
	for i := 1; i < doc.Len(); i++ {
		var text string
		switch doc.Block(i).Kind {
		case parser.Paragraph, parser.Heading, parser.TableCell:
			text = parser.PlainText(doc.Inlines(i))
		case parser.CodeBlock:
			start := doc.Block(i).Start
			line += strings.Count(source[pos:start], "\n")
			pos = start
			blocks[i].codeLine = line
			text = doc.Lines(i)
		case parser.HTMLBlock, parser.MathBlock:
			text = doc.Lines(i)
		}
		blocks[i].text = strings.ToLower(text)
	}
	return blocks
}
