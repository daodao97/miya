package codex

import (
	"encoding/json"

	agentmeta "miya/internal/agent/catalog"
	codex "miya/internal/agent/codex/native"
	mcpaccess "miya/internal/mcp/access"
)

func (b Adapter) HandleRequest(f codex.Frame) {
	c := b.host
	snap := c.Snapshot()
	switch f.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "item/tool/requestUserInput", "mcpServer/elicitation/request":
		var a codex.Approval
		if json.Unmarshal(f.Params, &a) != nil {
			if snap.Client != nil {
				go snap.Client.Reject(f.ID, "Malformed server request")
			}
			return
		}
		// Codex's own "kind" (a command approval's "command" or "stdin")
		// lands in Category, whose tag it shares; Miya's kind of request
		// follows from the method.
		a.Category = ""
		a.Async = false
		a.Agent = agentmeta.Codex
		a.ProfileID = snap.ProfileID
		a.Generation = snap.Generation
		a.ID = f.ID
		a.Method = f.Method
		a.Payload = f.Params
		for _, v := range c.Approvals() {
			if v.ProfileID == a.ProfileID && v.Generation == a.Generation && string(v.ID) == string(a.ID) {
				return
			}
		}
		if snap.Client != nil && c.RememberedMCPAccess(a) {
			client := snap.Client
			go func() {
				if err := client.Reply(a.ID, mcpaccess.Accepted()); err != nil {
					c.Dispatch(func() { c.SetStatus("Unable to respond to conversation approval: " + err.Error()) })
				}
			}()
			return
		}
		c.SetApprovals(append(append([]codex.Approval(nil), c.Approvals()...), a))
	default:
		if snap.Client != nil {
			client := snap.Client
			go client.Reject(f.ID, "This client does not yet support "+f.Method)
		}
		c.SetStatus("Unsupported server request: " + f.Method)
	}
}
