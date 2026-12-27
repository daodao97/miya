package protocol

const AgentConfigOp = "mcpAgentConfig"

type AgentConfigChange struct {
	Model  *string `json:"model,omitempty"`
	Effort *string `json:"effort,omitempty"`
	Reset  bool    `json:"reset,omitempty"`
}
