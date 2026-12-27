package composer

import (
	"strings"

	"miya/internal/bot"
	"miya/internal/chat/model"
)

func BotChoices(views []bot.View, home, query string) []model.ComposerChoice {
	var choices []model.ComposerChoice
	for _, v := range bot.EligibleRoles(views, home) {
		if strings.Contains(strings.ToLower(v.Name+" "+v.Purpose), strings.ToLower(query)) {
			detail := tr("Bot")
			if v.Purpose != "" {
				detail += " · " + v.Purpose
			}
			choices = append(choices, model.ComposerChoice{BotID: v.ID, Name: v.Name, Avatar: v.Avatar, Agent: model.NormalizeAgentID(v.Agent), Detail: detail})
		}
	}
	return choices
}

func InsertBotMention(value string, t ComposerToken, name string) string {
	if t.Kind != '@' || t.Start < 0 || t.End > len(value) || t.End < t.Start {
		return value
	}
	return value[:t.Start] + "@" + name + " " + value[t.End:]
}
