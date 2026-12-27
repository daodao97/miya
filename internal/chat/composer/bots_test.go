package composer

import (
	"miya/internal/bot"
	"testing"
)

func TestBotMention(t *testing.T) {
	views := []bot.View{{ID: "group", HomePath: "/g", Members: []string{"r"}}, {ID: "r", Name: "Code Reviewer", Purpose: "检查变更", HomePath: "/r"}, {ID: "s", Name: "Reviewer 2", HomePath: "/s"}}
	choices := BotChoices(views, "/g", "review")
	if len(choices) != 1 || choices[0].BotID != "r" || len(BotChoices(views, "/ordinary", "")) != 0 {
		t.Fatal(choices)
	}
	before := "请 @rev"
	if got := InsertBotMention(before+"检查", ComposerTokenAt(before, len(before)), choices[0].Name); got != "请 @Code Reviewer 检查" {
		t.Fatal(got)
	}
}
