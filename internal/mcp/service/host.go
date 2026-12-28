// Package service handles MCP requests on the background executor. It owns
// tool routing and caller verification, and reaches application state via Host.
package service

import (
	"context"
	"encoding/json"

	"miya/internal/async"
	"miya/internal/automation"
	"miya/internal/bot"
	"miya/internal/chat/model"
	dg "miya/internal/delegation"
	"miya/internal/delegation/coordinator"
	"miya/internal/interaction"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/memory/manager"
	"miya/internal/statecard"
)

type Host interface {
	Cwd() string
	ReferenceSource() string
	AllThreads() []model.Thread
	ProjectThreads(string) []model.Thread
	ThreadWithID(int) model.Thread
	ThreadWorkspace(int) string
	ThreadRef(model.Thread) model.ThreadRef
	ThreadTitle(model.Thread) string
	ResolveThread(int) (model.Thread, []model.Message, bool)
	ResolveReference(model.ThreadRef) (model.Thread, []model.Message, error)
	ReferenceState(model.ThreadRef) (known, loading bool)
	PrefetchThread(int)
	ThreadPacket(model.Thread, []model.Message) string
	HandoffState(int) (string, string)
	Submit(model.SendRequest) int
	LastSubmitError() string
	ParentOf(int) (int, bool)
	NoteDelegation(model.Thread, int, string)
	PrepareRuntime(model.ThreadRef, string) (async.Reply, error)
	Memories() *manager.Manager
	Collaboration() *coordinator.Coordinator
	StartCollaboration(model.Thread, string, coordinator.Args) (any, error)
	PrepareDelegation(model.Thread, coordinator.Args) (dg.StartInput, error)
	ApplicationConfig() any
	AgentConfig(model.Thread, *mcpproto.AgentConfigChange) (any, error)
	AgentList(model.Thread) map[string]any
	Automations() *automation.Runner
	AutomationOp(string, automation.Request) (any, error)
	AskUser(model.Thread, string, string) (json.RawMessage, chan bool)
	AskUserScoped(model.Thread, string, string, string) (json.RawMessage, chan bool)
	RememberedApprovalScope(string) bool
	WaitUser(json.RawMessage, chan bool) bool
	WaitUserContext(context.Context, json.RawMessage, chan bool) bool
	OnMain(func() (any, error)) (any, error)
	Dispatch(func())
	Approvals() []interaction.Request
	SetApprovals([]interaction.Request)
	// StateCard is a conversation's state card; WriteStateCard saves the one
	// the conversation's own tool call wrote.
	StateCard(model.Thread) (statecard.Card, bool)
	WriteStateCard(model.Thread, model.Message, statecard.Card) (statecard.Card, error)
	// Bot helpers for cross-project discovery and Markdown bot memory.
	BotIDForWorkspace(string) string
	IsRegisteredProject(string) bool
	RegisteredProjects() []mcpproto.ProjectInfo
	BotsList() []bot.View
	ForgetBotMemory(workspace, fact string) (bool, error)
	BotRules(workspace string) ([]string, error)
	AddBotRule(workspace, rule string) ([]string, bool, error)
	RemoveBotRule(workspace, selector string) ([]string, string, bool, error)
}

type Service struct{ host Host }

func New(host Host) *Service { return &Service{host: host} }
