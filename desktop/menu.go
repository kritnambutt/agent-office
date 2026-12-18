package main

import (
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// menu is the app's menu bar: the usual macOS app menu with Check for Updates… and Settings… under About, Edit
// (so copy and paste work in the harness), Go (back to the sessions, or the Agent Office in the
// browser) and Window. Elsewhere a Hive Deck menu holds Check for Updates…, Settings… and Quit.
func menu(app *application.App, checkForUpdates func(), win *application.WebviewWindow) *application.Menu {
	m := app.Menu.New()
	own := m.AddSubmenu("Hive Deck")
	if runtime.GOOS == "darwin" {
		own.AddRole(application.About)
		own.Add("Check for Updates…").OnClick(func(*application.Context) { checkForUpdates() })
		own.AddSeparator()
		settingsItem(own, win)
		own.AddSeparator()
		own.AddRole(application.ServicesMenu)
		own.AddSeparator()
		own.AddRole(application.Hide)
		own.AddRole(application.HideOthers)
		own.AddRole(application.UnHide)
		own.AddSeparator()
		own.AddRole(application.Quit)
	} else {
		own.Add("Check for Updates…").OnClick(func(*application.Context) { checkForUpdates() })
		settingsItem(own, win)
		own.AddSeparator()
		own.AddRole(application.Quit)
	}
	m.AddRole(application.EditMenu)
	goMenu(m.AddSubmenu("Go"), win)
	m.AddRole(application.WindowMenu)
	return m
}

// settingsItem opens the harness's Settings: in place on the harness, or by loading the harness with
// #settings from any other page of the office.
func settingsItem(own *application.Menu, win *application.WebviewWindow) {
	own.Add("Settings…").SetAccelerator("CmdOrCtrl+,").OnClick(func(*application.Context) {
		win.ExecJS("window.hiveDeckOpenSettings ? window.hiveDeckOpenSettings() : location.assign('/harness#settings')")
	})
}

// goMenu is the way back to the harness from wherever the window ended up, and the way out to the
// Agent Office.
func goMenu(g *application.Menu, win *application.WebviewWindow) {
	g.Add("Sessions").SetAccelerator("CmdOrCtrl+Shift+H").OnClick(func(*application.Context) {
		if at := officeOrigin(); at != "" {
			win.SetURL(at + "/harness")
		}
	})
	g.Add("Back").SetAccelerator("CmdOrCtrl+[").OnClick(func(*application.Context) { win.ExecJS("history.back()") })
	g.AddSeparator()
	g.Add("Open Agent Office in Browser").SetAccelerator("CmdOrCtrl+Shift+O").OnClick(func(*application.Context) {
		win.ExecJS("window.hiveDeckOpenOffice && window.hiveDeckOpenOffice()")
	})
}
