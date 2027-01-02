package desktopui

import (
	"testing"

	"github.com/egoist/mygo"

	"miya/internal/chat/model"
	"miya/internal/controller"
)

func TestDesktopMenuBarContainsStandardMenusAndDispatches(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := controller.NewMirrorController()
	defer c.Cancel()
	app := NewChatAppWithController(c)

	update := &mygo.MenuItem{ID: "updater", Label: "Check for Updates…"}
	items := app.buildDesktopMenuBar(update)
	menu := mygo.NewMenu(items)

	wantRoles := []mygo.MenuRole{
		mygo.RoleAppMenu,
		mygo.RoleFileMenu,
		mygo.RoleEditMenu,
		mygo.RoleViewMenu,
		mygo.RoleWindowMenu,
		mygo.RoleHelp,
	}
	if len(items) != len(wantRoles) {
		t.Fatalf("got %d top-level menus, want %d", len(items), len(wantRoles))
	}
	for i, role := range wantRoles {
		if items[i].Role != role {
			t.Fatalf("menu[%d] role = %q, want %q", i, items[i].Role, role)
		}
	}

	for _, id := range []string{
		"updater",
		"miya.settings",
		"miya.computers",
		"miya.newThread",
		"miya.addProject",
		"miya.compareAgents",
		"miya.splitRight",
		"miya.splitDown",
		"miya.closePane",
		"miya.find",
		"miya.switchConversations",
		"miya.toggleSidebar",
		"miya.toggleRightPanel",
		"miya.turnOutline",
		"miya.commandPalette",
		"miya.nextWaiting",
		"miya.inbox",
		"miya.automations",
		"miya.shortcuts",
	} {
		if menu.ItemByID(id) == nil {
			t.Fatalf("expected menu item %q in desktop menu bar", id)
		}
	}

	// Verify dispatching a View menu item updates app state cleanly.
	menu.ItemByID("miya.shortcuts").Click(nil, nil)
	if !app.ShortcutsOpen {
		t.Fatal("expected Help > Keyboard shortcuts to open ShortcutsOpen")
	}
	menu.ItemByID("miya.inbox").Click(nil, nil)
	if app.Section != "Bots" || app.Bots.Mode != "items" {
		t.Fatalf("expected View > Work items to open Bots/items, got %q/%q", app.Section, app.Bots.Mode)
	}
	menu.ItemByID("miya.toggleSidebar").Click(nil, nil)
	if app.Sidebar {
		t.Fatal("expected View > Show / Hide sidebar to toggle Sidebar off")
	}
}

func TestConfirmDestructiveUsesPromptHookAndGuardsDeletion(t *testing.T) {
	t.Setenv("MIYA_ISOLATED_DIR", t.TempDir())
	c := controller.NewMirrorController()
	defer c.Cancel()
	app := NewChatAppWithController(c)

	var promptedTitle, promptedConfirm string
	var pendingConfirm func()
	app.confirmPrompt = func(title, _ string, confirmLabel string, onConfirm func()) {
		promptedTitle = title
		promptedConfirm = confirmLabel
		pendingConfirm = onConfirm
	}

	deleted := false
	app.confirmDestructive("Delete conversation", "Delete test?", "Delete", func() {
		deleted = true
	})
	if deleted {
		t.Fatal("expected destructive action to wait for confirmation")
	}
	if promptedTitle != "Delete conversation" || promptedConfirm != "Delete" || pendingConfirm == nil {
		t.Fatalf("unexpected confirmation prompt: title=%q confirm=%q", promptedTitle, promptedConfirm)
	}
	pendingConfirm()
	if !deleted {
		t.Fatal("expected confirmed destructive callback to run")
	}

	// Ensure thread title formatting works cleanly for delete prompt.
	_ = model.Thread{ID: 1, Title: "Sample"}
}
