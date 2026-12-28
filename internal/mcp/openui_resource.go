package mcp

import (
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/openui"
)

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
					Text:     openui.GuideMarkdown,
				},
			},
		}, nil
	default:
		return nil, &mcpproto.Error{Code: -32002, Message: "resource not found: " + uri}
	}
}
