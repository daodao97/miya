package mcp

import mcpproto "miya/internal/mcp/protocol"

const openUIGuideURI = "miya://openui/guide"

type mcpResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type mcpResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
}

var staticResources = []mcpResource{
	{
		URI:         openUIGuideURI,
		Name:        "openui-guide",
		Title:       "Miya Native Intelligent UI (OpenUI Lang 1.0) Reference",
		Description: "Exact positional component signatures, state bindings, actions, and built-in functions for rendering inline native interactive UI via ```openui blocks on Miya desktop and mobile.",
		MimeType:    "text/markdown",
	},
}

const openUIGuideText = `# Miya Native Intelligent UI (OpenUI Lang 1.0)

Output a fenced ` + "```openui" + ` block inline in your reply to render native interactive UI on both desktop and mobile (no WebView, no external network requests). Reserve ` + "`show_ui`" + ` for custom HTML/Canvas pages.

## Core Syntax Rules
- Put ` + "`root = Card([...])`" + ` or ` + "`root = Col([...])`" + ` on the **first line** for progressive streaming.
- **Positional arguments only** (no named component props; use ` + "`null`" + ` to skip an optional arg).
- Reactive state variables start with ` + "`$`" + ` (e.g. ` + "`$count = 4`" + `, ` + "`$tab = \"overview\"`" + `). User edits to ` + "`$var`" + ` are preserved across streaming updates.
- Expressions support arithmetic, comparisons, ternary ` + "`cond ? a : b`" + `, array/object literals, property access, and ` + "`@Fn(...)`" + ` built-ins.

## Actions
- ` + "`@Set($var, expr)`" + ` — update state locally.
- ` + "`@Reset($var1, ...)`" + ` — restore initial default(s).
- ` + "`@CopyToClipboard(text)`" + ` — copy text to the clipboard.
- ` + "`@OpenUrl(url)`" + ` — open an ` + "`http(s)://`" + ` URL in the system browser.
- ` + "`@ToAssistant(message, context?)`" + ` — validate enclosing ` + "`Form`" + ` fields and send a follow-up message to this conversation without clearing the user's draft.

## Layout Primitives
- ` + "`Col(children, gap?, align?)`" + `
- ` + "`Row(children, gap?, align?, justify?, wrap?)`" + ` (` + "`justify`" + `: ` + "`start`" + `|` + "`center`" + `|` + "`end`" + `|` + "`between`" + `)
- ` + "`Grid(children, columns?, minChildWidth?, gap?)`" + `
- ` + "`Card(children, variant?, gap?, padding?)`" + ` (` + "`variant`" + `: ` + "`outline`" + `|` + "`soft`" + `|` + "`sunk`" + `|` + "`clear`" + `; nested cards automatically omit outer borders)
- ` + "`Box(children?, direction?, gap?, padding?, background?, radius?, border?, width?, height?, flex?, align?, justify?, wrap?)`" + `
- ` + "`Carousel(children, itemWidth?, gap?)`" + ` · ` + "`Popover(trigger, content)`" + ` · ` + "`Divider()`" + ` · ` + "`Spacer(size?)`" + `

## Content & Typography
- ` + "`Title(text, size?)`" + ` (` + "`sm`" + `|` + "`md`" + `|` + "`lg`" + `|` + "`xl`" + `)
- ` + "`Text(text, size?, color?, weight?, italic?, strike?)`" + `
- ` + "`Caption(text, color?)`" + ` · ` + "`Label(text)`" + ` · ` + "`Markdown(md)`" + ` · ` + "`Code(code, lang?)`" + ` · ` + "`Math(tex)`" + `
- ` + "`Badge(text, color?, icon?)`" + ` (` + "`color`" + `: ` + "`neutral`" + `|` + "`info`" + `|` + "`success`" + `|` + "`warning`" + `|` + "`danger`" + `|` + "`purple`" + `|` + "`pink`" + `)
- ` + "`Callout(variant, title, description)`" + ` · ` + "`Quote(text, cite?)`" + ` · ` + "`Link(label, url)`" + `
- ` + "`List(items, variant?)`" + ` (` + "`bullet`" + `|` + "`number`" + `|` + "`none`" + `|` + "`timeline`" + `) · ` + "`ListItem(title, subtitle?, trailing?)`" + `
- ` + "`Icon(name, size?, color?)`" + ` · ` + "`Flashcard(front, back, hint?)`" + ` · ` + "`Celebration(when)`" + `

## Interactive Controls & Forms
- ` + "`Button(label, action?, variant?, color?, size?, icon?, disabled?, block?)`" + ` (` + "`variant`" + `: ` + "`solid`" + `|` + "`outline`" + `|` + "`soft`" + `|` + "`ghost`" + `)
- ` + "`IconButton(icon, action?, label?, variant?)`" + `
- ` + "`Pressable(children, action?, selected?, padding?)`" + `
- ` + "`Form(children)`" + ` — validates registered fields before running ` + "`@ToAssistant`" + `; rules object supports ` + "`{required, min, max, minLength, maxLength, email, url, numeric, pattern}`" + `
- ` + "`Input($var, label?, type?, placeholder?, rules?)`" + ` (` + "`type`" + `: ` + "`text`" + `|` + "`number`" + `)
- ` + "`TextArea($var, label?, placeholder?, rows?, rules?)`" + `
- ` + "`Select($var, options, label?, placeholder?, rules?)`" + ` (` + "`options`" + `: ` + "`string[]`" + ` or ` + "`{value, label}[]`" + `)
- ` + "`SegmentedControl($var, options, block?)`" + `
- ` + "`Slider($var, min, max, step?, label?, unit?, marks?)`" + `
- ` + "`Checkbox($var, label, lineThrough?, rules?)`" + `
- ` + "`RadioGroup($var, options, label?, variant?, rules?)`" + ` (` + "`variant`" + `: ` + "`list`" + `|` + "`pills`" + `|` + "`cards`" + `)
- ` + "`DatePicker($var, label?, min?, max?, rules?)`" + ` · ` + "`Timer($seconds, label?)`" + `

## Data, Charts & Vector Graphics
- ` + "`Table(columns, rows)`" + ` — numeric columns auto-align right with tabular figures; cells may contain components.
- ` + "`Chart(type, data, x?, series?, format?, stacked?, height?)`" + `
  - ` + "`type`" + `: ` + "`bar`" + `|` + "`horizontal-bar`" + `|` + "`line`" + `|` + "`area`" + `|` + "`pie`" + `|` + "`donut`" + `|` + "`scatter`" + `
  - ` + "`data`" + `: array of objects, e.g. ` + "`[{q: \"Q1\", rev: 120, cost: 60}, ...]`" + `, ` + "`x: \"q\"`" + `, ` + "`series: [\"rev\", \"cost\"]`" + `
  - ` + "`format`" + `: ` + "`number`" + `|` + "`percent`" + `
- ` + "`Svg(children, viewBox, label?, width?, height?)`" + ` — e.g. ` + "`Svg([...], \"0 0 600 220\", \"Architecture\")`" + `. Prefer ` + "`Svg`" + ` (or layered ` + "`Card`" + `/` + "`Grid`" + `/` + "`Row`" + ` blocks) over ASCII box-drawing diagrams (` + "`┌─┐`" + `) for architecture, pipeline, and flow diagrams.
  - ` + "`G(children, transform?, opacity?)`" + `
  - ` + "`Rect(x, y, width, height, fill?, stroke?, strokeWidth?, opacity?, rx?)`" + `
  - ` + "`Circle(cx, cy, r, fill?, stroke?, strokeWidth?, opacity?)`" + ` · ` + "`Ellipse(cx, cy, rx, ry, fill?, stroke?, strokeWidth?, opacity?)`" + `
  - ` + "`Line(x1, y1, x2, y2, stroke?, strokeWidth?, opacity?)`" + ` · ` + "`Path(d, fill?, stroke?, strokeWidth?, opacity?)`" + `
  - ` + "`Polyline(points, fill?, stroke?, strokeWidth?, opacity?)`" + ` · ` + "`Polygon(points, fill?, stroke?, strokeWidth?, opacity?)`" + `
  - ` + "`SvgText(text, x, y, size?, fill?, anchor?, weight?)`" + ` (` + "`anchor`" + `: ` + "`start`" + `|` + "`middle`" + `|` + "`end`" + `; ` + "`weight`" + `: ` + "`normal`" + `|` + "`medium`" + `|` + "`semibold`" + `|` + "`bold`" + `)
  - Colors: ` + "`surface`" + `, ` + "`ink`" + `, ` + "`muted`" + `, ` + "`faint`" + `, ` + "`info`" + `, ` + "`success`" + `, ` + "`warning`" + `, ` + "`danger`" + `, ` + "`purple`" + `, ` + "`pink`" + `, ` + "`chart1`" + `..` + "`chart6`" + `, ` + "`none`" + `, or ` + "`#hex`" + `.

## Built-in Functions
- Collections: ` + "`@Each(arr, \"x\", expr)`" + `, ` + "`@Filter`" + `, ` + "`@Sort`" + `, ` + "`@Count`" + `, ` + "`@First`" + `, ` + "`@Last`" + `, ` + "`@Sum`" + `, ` + "`@Avg`" + `, ` + "`@Min`" + `, ` + "`@Max`" + `, ` + "`@Includes`" + `, ` + "`@Toggle`" + `, ` + "`@Append`" + `, ` + "`@Remove`" + `, ` + "`@Unique`" + `, ` + "`@Take`" + `, ` + "`@Slice`" + `, ` + "`@Range`" + `, ` + "`@Flatten`" + `, ` + "`@Chunk`" + `
- Analytics: ` + "`@GroupBy`" + `, ` + "`@Pivot`" + `, ` + "`@Top`" + `, ` + "`@Between`" + `, ` + "`@Bucket`" + `, ` + "`@Cumulative`" + `, ` + "`@MovingAvg`" + `, ` + "`@Histogram`" + `, ` + "`@Stats`" + `
- Math & Finance: ` + "`@Round`" + `, ` + "`@Abs`" + `, ` + "`@Floor`" + `, ` + "`@Ceil`" + `, ` + "`@Clamp`" + `, ` + "`@Percent`" + `, ` + "`@Lerp`" + `, ` + "`@Pow`" + `, ` + "`@Sqrt`" + `, ` + "`@Allocate`" + `, ` + "`@Payment`" + `, ` + "`@Convert`" + `, ` + "`@Change`" + `
- Text & Dates: ` + "`@Format`" + `, ` + "`@Join`" + `, ` + "`@Plural`" + `, ` + "`@Pad`" + `, ` + "`@Upper`" + `, ` + "`@Lower`" + `, ` + "`@Trim`" + `, ` + "`@Split`" + `, ` + "`@Replace`" + `, ` + "`@Duration`" + `, ` + "`@Default`" + `, ` + "`@Now`" + `, ` + "`@Today`" + `, ` + "`@FormatDate`" + `, ` + "`@AddDays`" + `, ` + "`@AddMonths`" + `, ` + "`@DaysBetween`" + `
`

func listResources() map[string]any {
	return map[string]any{"resources": staticResources}
}

func readResource(uri string) (map[string]any, *mcpproto.Error) {
	switch uri {
	case openUIGuideURI:
		return map[string]any{
			"contents": []mcpResourceContent{
				{
					URI:      openUIGuideURI,
					MimeType: "text/markdown",
					Text:     openUIGuideText,
				},
			},
		}, nil
	default:
		return nil, &mcpproto.Error{Code: -32002, Message: "resource not found: " + uri}
	}
}
