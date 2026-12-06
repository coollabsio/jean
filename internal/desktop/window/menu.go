package window

import (
	"runtime"

	"github.com/egoist/mygo"
)

// InstallMenu sets the macOS menu bar of src-tauri's create_app_menu. Its
// custom items send the page the menu-* events Tauri's on_menu_event did.
// Linux and Windows keep MyGo's default, no menu bar, as Tauri had none.
// It replaces MyGo's default macOS menu, whose View and Window menus would
// take Jean's own shortcuts (Cmd+M, Cmd+=, Cmd+0).
func InstallMenu() {
	if runtime.GOOS != "darwin" {
		return
	}
	mygo.App.SetMenu(mygo.NewMenu(menuTemplate(func(event string) { broadcastValue(event, nil) })))
}

func menuTemplate(emit func(event string)) []*mygo.MenuItem {
	item := func(label, accelerator, event string) *mygo.MenuItem {
		return &mygo.MenuItem{
			Label:       label,
			Accelerator: accelerator,
			Click:       func(*mygo.MenuItem, *mygo.Window) { emit(event) },
		}
	}
	focused := func(fn func(*mygo.Window)) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if w := mygo.FocusedWindow(); w != nil {
				fn(w)
			}
		}
	}
	return []*mygo.MenuItem{
		{Label: "Jean", Submenu: []*mygo.MenuItem{
			item("About Jean", "", "menu-about"),
			mygo.Separator(),
			item("Check for Updates...", "", "menu-check-updates"),
			mygo.Separator(),
			item("Preferences...", "CmdOrCtrl+,", "menu-preferences"),
			mygo.Separator(),
			{Role: mygo.RoleHide, Label: "Hide Jean"},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit, Label: "Quit Jean"},
		}},
		{Label: "Edit", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo},
			{Role: mygo.RoleRedo},
			mygo.Separator(),
			{Role: mygo.RoleCut},
			{Role: mygo.RoleCopy},
			{Role: mygo.RolePaste},
			{Role: mygo.RoleSelectAll},
		}},
		{Label: "View", Submenu: []*mygo.MenuItem{
			item("Toggle Left Sidebar", "", "menu-toggle-left-sidebar"),
			item("Toggle File Browser", "CmdOrCtrl+Shift+B", "menu-toggle-file-browser"),
			item("Toggle Right Sidebar", "", "menu-toggle-right-sidebar"),
			mygo.Separator(),
			item("Toggle Terminal", "CmdOrCtrl+`", "menu-toggle-terminal"),
			item("Toggle Browser", "CmdOrCtrl+Shift+`", "menu-toggle-browser"),
		}},
		{Label: "Window", Submenu: []*mygo.MenuItem{
			item("Magic Menu", "CmdOrCtrl+M", "menu-magic-menu"),
			item("Quick Menu", "CmdOrCtrl+.", "menu-quick-menu"),
			mygo.Separator(),
			// Plain items: the Minimize role would take Cmd+M from Magic Menu.
			{Label: "Minimize", Click: focused((*mygo.Window).Minimize)},
			{Label: "Zoom", Click: focused((*mygo.Window).ToggleMaximize)},
		}},
	}
}
