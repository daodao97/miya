package desktopui

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
)

// installDesktopMenuBar configures the macOS top menu bar with Miya's standard
// App, File, Edit, View, Window, and Help menus. It is safe to call again on
// locale changes because it rebuilds the menu from scratch without mutating a
// prior menu in place.
func (app *App) installDesktopMenuBar() {
	if runtime.GOOS != "darwin" || app.Mobile {
		return
	}
	mygo.App.SetMenu(mygo.NewMenu(app.buildDesktopMenuBar(updater.MenuItem())))
}

func (app *App) menuTargetApp(win *mygo.Window) *App {
	if app.WorkspaceHub != nil && win != nil {
		for _, ww := range app.WorkspaceHub.windows {
			if ww.window == win {
				if target := app.WorkspaceHub.Sessions[ww.id]; target != nil {
					return target
				}
			}
		}
	}
	return app.activeWorkspaceApp()
}

func (app *App) runMenuAction(win *mygo.Window, ensureWindow bool, fn func(*App)) {
	target := app.menuTargetApp(win)
	if ensureWindow {
		host := target.hostWindow()
		if host == nil || host.IsDestroyed() {
			if app.openWindow != nil {
				app.openWindow()
			}
			host = target.hostWindow()
		}
		if host != nil && !host.IsDestroyed() {
			host.Show()
			host.Focus()
		}
	}
	run := func() {
		fn(target)
		target.Bump()
	}
	if host := target.hostWindow(); host != nil && !host.IsDestroyed() {
		host.Update(run)
		return
	}
	run()
}

// buildDesktopMenuBar returns the macOS menu bar template for Miya.
func (app *App) buildDesktopMenuBar(updateItem *mygo.MenuItem) []*mygo.MenuItem {
	action := func(ensureWindow bool, fn func(*App)) func(*mygo.MenuItem, *mygo.Window) {
		return func(_ *mygo.MenuItem, win *mygo.Window) {
			app.runMenuAction(win, ensureWindow, fn)
		}
	}

	appSubmenu := []*mygo.MenuItem{
		{Role: mygo.RoleAbout},
	}
	if updateItem != nil {
		appSubmenu = append(appSubmenu, updateItem)
	}
	appSubmenu = append(appSubmenu,
		mygo.Separator(),
		&mygo.MenuItem{
			ID:          "miya.settings",
			Label:       tr("Settings…"),
			Accelerator: "CmdOrCtrl+,",
			Click:       action(false, func(a *App) { a.openSettings(-1) }),
		},
		&mygo.MenuItem{
			ID:    "miya.computers",
			Label: tr("Paired computers…"),
			Click: action(true, func(a *App) {
				preferred := ""
				if a.WorkspaceHub != nil {
					preferred = a.WorkspaceHub.shownID(a)
				}
				a.manageComputers(preferred)
			}),
		},
		mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleServices},
		mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleHide},
		&mygo.MenuItem{Role: mygo.RoleHideOthers},
		&mygo.MenuItem{Role: mygo.RoleUnhide},
		mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleQuit},
	)

	fileSubmenu := []*mygo.MenuItem{
		{
			ID:          "miya.newThread",
			Label:       tr("New thread"),
			Accelerator: "CmdOrCtrl+N",
			Click:       action(true, func(a *App) { a.newProjectThread() }),
		},
		{
			ID:    "miya.addProject",
			Label: tr("Add project…"),
			Click: action(true, func(a *App) { a.OpenProjectDialog() }),
		},
		{
			ID:    "miya.compareAgents",
			Label: tr("Compare agents…"),
			Click: action(true, func(a *App) { a.OpenCompareAgents() }),
		},
		mygo.Separator(),
		{
			ID:          "miya.splitRight",
			Label:       tr("Split pane right"),
			Accelerator: "CmdOrCtrl+D",
			Click:       action(true, func(a *App) { a.SplitActivePane(SplitHorizontal, 0) }),
		},
		{
			ID:          "miya.splitDown",
			Label:       tr("Split pane down"),
			Accelerator: "CmdOrCtrl+Shift+D",
			Click:       action(true, func(a *App) { a.SplitActivePane(SplitVertical, 0) }),
		},
		{
			ID:          "miya.closePane",
			Label:       tr("Close active pane"),
			Accelerator: "CmdOrCtrl+Shift+W",
			Click:       action(true, func(a *App) { a.CloseActivePane() }),
		},
		mygo.Separator(),
		{Role: mygo.RoleClose},
	}

	editSubmenu := []*mygo.MenuItem{
		{Role: mygo.RoleUndo},
		{Role: mygo.RoleRedo},
		mygo.Separator(),
		{Role: mygo.RoleCut},
		{Role: mygo.RoleCopy},
		{Role: mygo.RolePaste},
		{Role: mygo.RolePasteAndMatchStyle},
		{Role: mygo.RoleDelete},
		{Role: mygo.RoleSelectAll},
		mygo.Separator(),
		{
			ID:          "miya.find",
			Label:       tr("Find in conversation"),
			Accelerator: "CmdOrCtrl+F",
			Click:       action(true, func(a *App) { a.openFind() }),
		},
		{
			ID:          "miya.switchConversations",
			Label:       tr("Search / Switch conversations"),
			Accelerator: "CmdOrCtrl+K",
			Click:       action(true, func(a *App) { a.openConversationSwitcher() }),
		},
	}

	viewSubmenu := []*mygo.MenuItem{
		{
			ID:          "miya.toggleSidebar",
			Label:       tr("Show / Hide sidebar"),
			Accelerator: "CmdOrCtrl+B",
			Click:       action(true, func(a *App) { a.toggleSidebar() }),
		},
		{
			ID:          "miya.toggleRightPanel",
			Label:       tr("Show / Hide right panel"),
			Accelerator: "CmdOrCtrl+Alt+B",
			Click:       action(true, func(a *App) { a.toggleRightPanel() }),
		},
		mygo.Separator(),
		{
			ID:          "miya.turnOutline",
			Label:       tr("Jump to turn"),
			Accelerator: "CmdOrCtrl+Shift+J",
			Click:       action(true, func(a *App) { a.openTurnOutline() }),
		},
		{
			ID:          "miya.commandPalette",
			Label:       tr("Command palette"),
			Accelerator: "CmdOrCtrl+Shift+P",
			Click:       action(true, func(a *App) { a.openCommandPalette() }),
		},
		{
			ID:          "miya.nextWaiting",
			Label:       tr("Next waiting conversation"),
			Accelerator: "CmdOrCtrl+J",
			Click:       action(true, func(a *App) { a.jumpToNextWaiting() }),
		},
		mygo.Separator(),
		{
			ID:    "miya.inbox",
			Label: tr("Work items"),
			Click: action(true, func(a *App) {
				a.closeMenus()
				a.Bots.Mode = "items"
				a.Section = "Bots"
			}),
		},
		{
			ID:    "miya.automations",
			Label: tr("Automations"),
			Click: action(true, func(a *App) { a.ShowAutomations() }),
		},
		mygo.Separator(),
		{Role: mygo.RoleToggleFullScreen},
	}

	windowSubmenu := []*mygo.MenuItem{
		{Role: mygo.RoleMinimize},
		{Role: mygo.RoleZoom},
		mygo.Separator(),
		{Role: mygo.RoleFront},
	}

	helpSubmenu := []*mygo.MenuItem{
		{
			ID:          "miya.shortcuts",
			Label:       tr("Keyboard shortcuts"),
			Accelerator: "F1",
			Click: action(true, func(a *App) {
				a.closeMenus()
				a.ShortcutsOpen = true
			}),
		},
	}

	return []*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: appSubmenu},
		{Role: mygo.RoleFileMenu, Submenu: fileSubmenu},
		{Role: mygo.RoleEditMenu, Submenu: editSubmenu},
		{Role: mygo.RoleViewMenu, Submenu: viewSubmenu},
		{Role: mygo.RoleWindowMenu, Submenu: windowSubmenu},
		{Role: mygo.RoleHelp, Submenu: helpSubmenu},
	}
}
