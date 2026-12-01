package pi

import (
	"context"
	"encoding/json"
)

// Command is a slash command pi runs itself: an extension's command, a
// prompt template or a skill (named "skill:<name>").
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
}

// Commands asks a pi started without a session for the commands its
// extensions, prompt templates and skills add in cwd.
func Commands(ctx context.Context, o Options) ([]Command, error) {
	o.SessionFile = ""
	o.Args = append(append([]string(nil), o.Args...), "--no-session")
	c, err := Start(ctx, o, nil, nil)
	if err != nil {
		return nil, err
	}
	defer c.Stop()
	e, err := c.Call(ctx, map[string]any{"type": "get_commands"})
	if err != nil {
		return nil, err
	}
	var data struct {
		Commands []Command `json:"commands"`
	}
	if err := json.Unmarshal(e.Data, &data); err != nil {
		return nil, err
	}
	return data.Commands, nil
}
