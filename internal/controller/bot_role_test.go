package controller

import (
	"encoding/json"
	"strings"
	"testing"

	"miya/internal/bot"
	"miya/internal/chat/model"
	"miya/internal/delegation/coordinator"
	projectmodel "miya/internal/project/model"
)

func TestSpecialistRoleDelegation(t *testing.T) {
	project := t.TempDir()
	c := newTestBotController(t, projectmodel.Project{Name: "miya", Path: project})
	c.ClaudeBinary = "claude"
	owner, err := c.CreateBot(bot.CreateInput{Name: "Scout", Agent: model.AgentClaude, Policy: "never"})
	if err != nil {
		t.Fatal(err)
	}
	role, err := c.CreateBot(bot.CreateInput{Name: "Reviewer", Agent: model.AgentClaude, Purpose: "Review accessibility", Policy: "on-request"})
	if err != nil {
		t.Fatal(err)
	}
	mem := "Private role memory"
	if _, err := c.SaveBotFiles(bot.FilesUpdate{ID: role.ID, Memory: &mem}); err != nil {
		t.Fatal(err)
	}
	caller := model.Thread{ID: 1, ServerID: "scout", Agent: model.AgentClaude}
	c.ProjectCache[owner.HomePath] = []model.Thread{caller}
	raw, _ := json.Marshal(map[string]string{"project": project, "role_id": role.ID, "request_id": "a", "task": "Check contrast"})
	a, err := coordinator.Decode("start_task", raw)
	if err != nil {
		t.Fatal(err)
	}
	in, err := c.prepareDelegation(caller, a)
	if err != nil {
		t.Fatal(err)
	}
	if in.RoleID != role.ID || in.RoleName != role.Name || in.Workspace != project || in.Effective.Policy != "on-request" || !strings.Contains(in.Snapshot, "Review accessibility") || strings.Contains(in.Snapshot, mem) {
		t.Fatalf("unexpected routing: %+v", in)
	}
	caller.PermissionPolicy = "on-request"
	a.Access = "full"
	if _, err := c.prepareDelegation(caller, a); err == nil {
		t.Fatal("caller policy bypassed")
	}
	a.Access = ""
	a.RoleID = owner.ID
	if _, err := c.prepareDelegation(caller, a); err == nil {
		t.Fatal("self routing")
	}
	a.RoleID = role.ID
	if _, err := c.prepareDelegation(model.Thread{ID: 2, ServerID: "ordinary", Agent: model.AgentClaude}, a); err == nil {
		t.Fatal("ordinary caller could use bot role")
	}
	if _, err := coordinator.Decode("send_thread", raw); err == nil {
		t.Fatal("role accepted on existing thread")
	}
}

func TestGroupRoleRouting(t *testing.T) {
	c := newTestBotController(t)
	c.ClaudeBinary = "claude"
	room, err := c.CreateBot(bot.CreateInput{Name: "Release", Agent: model.AgentClaude, Starters: []bot.Starter{{Name: "Code review", Purpose: "Check correctness"}, {Name: "Docs", Purpose: "Write notes"}}})
	if err != nil {
		t.Fatal(err)
	}
	outside, err := c.CreateBot(bot.CreateInput{Name: "Other", Agent: model.AgentClaude})
	if err != nil {
		t.Fatal(err)
	}
	caller := model.Thread{ID: 77, Agent: model.AgentClaude, ServerID: "group"}
	c.ProjectCache[room.HomePath] = []model.Thread{caller}
	req := model.SendRequest{Text: "@Docs prepare the changelog"}
	if _, _, err := c.prepareBotTurn(caller, &req, room.HomePath); err != nil || !strings.Contains(req.TurnNote, room.Members[1]) || strings.Contains(req.TurnNote, outside.ID) {
		t.Fatal(err, req.TurnNote)
	}
	c.botsState.recipients = map[int][]string{caller.ID: req.GroupRecipients}
	if len(req.GroupRecipients) != 1 || req.GroupRecipients[0] != room.Members[1] {
		t.Fatal(req.GroupRecipients)
	}
	if _, err := c.prepareDelegation(caller, coordinator.Args{RoleID: room.Members[0], Task: "Misdirected"}); err == nil {
		t.Fatal("unmentioned member allowed")
	}
	a := coordinator.Args{RoleID: room.Members[1], Task: "Draft changelog", RequestID: "msg"}
	in, err := c.prepareDelegation(caller, a)
	if err != nil || in.RoleName != "Docs" || in.Effective.Policy != "read" || in.Workspace != room.HomePath {
		t.Fatal(err, in)
	}
	worker := model.SendRequest{Origin: "delegation", Text: in.Snapshot}
	if _, _, err := c.prepareBotTurn(model.Thread{}, &worker, room.HomePath); err != nil || worker.TurnNote != "" {
		t.Fatal(err, worker.TurnNote)
	}
	a.Access = "full"
	if _, err = c.prepareDelegation(caller, a); err == nil {
		t.Fatal("write access to discussion")
	}
	a.Access = ""
	delete(c.botsState.recipients, caller.ID)
	a.RoleID = outside.ID
	if _, err = c.prepareDelegation(caller, a); err == nil {
		t.Fatal("non-member allowed")
	}
	ids := room.Members[:1]
	if _, err = c.UpdateBot(bot.UpdateInput{ID: room.ID, Version: room.Version, Members: &ids}); err != nil {
		t.Fatal(err)
	}
	a.RoleID = room.Members[1]
	if _, err = c.prepareDelegation(caller, a); err == nil {
		t.Fatal("removed member allowed")
	}
}
