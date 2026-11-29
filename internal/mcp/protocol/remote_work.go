package protocol

const RemoteWorkTool = "remote_work"
const RemoteWorkOp = "mcpRemoteWork"

type RemoteWorkArgs struct {
	Action    string   `json:"action"`
	Workspace string   `json:"workspace,omitempty"`
	Project   string   `json:"project,omitempty"`
	Path      string   `json:"path,omitempty"`
	Text      *string  `json:"text,omitempty"`
	Argv      []string `json:"argv,omitempty"`
}
