package nschat

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"miya/internal/chat/model"
	"miya/internal/nswidgets"
)

func TestAssistantRendersOpenUIInteractiveCardAndSVG(t *testing.T) {
	openUISrc := "Here is a summary:\n\n```openui\n$count = 1\nroot = Card([\n  CardHeader(\"Release Readiness\", \"Live check\"),\n  Row([Badge(\"Ready\", \"success\"), Text(\"Count: \" + $count)]),\n  Row([\n    Button(\"Increment\", @Set($count, $count + 1), \"primary\"),\n    Button(\"Send\", @ToAssistant(\"Ship v\" + $count)),\n    Button(\"Copy\", @CopyToClipboard(\"v\" + $count))\n  ]),\n  Svg(\"<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 120 40'><rect x='4' y='4' width='112' height='32' rx='6' fill='#007aff'/></svg>\", 120, 40)\n])\n```\n\nDone."
	var prompts []string
	c := &conversation{thread: model.Thread{
		ID: 1, HistoryLoaded: true,
		Messages: []model.Message{
			{ID: 1, Role: "user", Content: "Show status"},
			{ID: 2, Role: "assistant", Status: "completed", Content: openUISrc},
		},
	}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(nswidgets.Theme())
		c.rev = core.NewSignal(cx, 0)
		return View{
			Thread: c.get,
			OnOpenUIPrompt: func(text string, _ any) {
				prompts = append(prompts, text)
			},
		}
	}, nsgotest.Size(800, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	if !app.Exists("text:Release Readiness") || !app.Exists("text:Count: 1") {
		t.Fatalf("OpenUI card did not render: %v", app.Texts())
	}
	app.Press("label:Increment")
	app.Settle()
	if !app.Exists("text:Count: 2") {
		t.Fatalf("reactive $count did not increment: %v", app.Texts())
	}
	app.Press("label:Send")
	app.Settle()
	if len(prompts) != 1 || prompts[0] != "Ship v2" {
		t.Fatalf("OnOpenUIPrompt = %v, want [Ship v2]", prompts)
	}
	app.Press("id:reply-2-openui-1 >> label:Copy")
	app.Settle()
	if app.Clipboard != "v2" {
		t.Fatalf("Clipboard = %q, want v2", app.Clipboard)
	}
}
