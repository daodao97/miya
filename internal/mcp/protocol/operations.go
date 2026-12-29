package protocol

const (
	UIOp            = "mcpUI"
	PanelOp         = "mcpPanel"
	PanelControlOp  = "mcpPanelControl"
	LayoutOp        = "mcpLayout"
	LayoutControlOp = "mcpLayoutControl"
)

var operations = map[string]bool{
	RemoteWorkOp: true,
	UIOp:         true,
	PanelOp:      false, PanelControlOp: true, LayoutOp: false, LayoutControlOp: false, AgentConfigOp: false,
	"mcpDesktopControl": true, "mcpMemory": false, "mcpThreads": false, "mcpRead": false,
	"mcpStatus": false, "mcpDelegate": false, "mcpLegacyTask": false, "mcpCollaboration": false,
	"mcpAutomationList": false, "mcpAutomationCreate": true, "mcpAutomationUpdate": true, "mcpAutomationWake": true,
	"mcpReportResult": false, "mcpRuntime": false, "mcpStateCard": false, "mcpFollowUp": false, "mcpBot": false,
}

func IsOperation(name string) bool  { _, ok := operations[name]; return ok }
func WaitsForUser(name string) bool { return operations[name] }
