package main

import (
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// menu is the app's menu bar: the usual macOS app menu with Check for Updates… under About, Edit
// (so copy and paste work in the harness) and Window. Elsewhere an Agent Office menu holds Check
// for Updates… and Quit.
func menu(app *application.App, checkForUpdates func()) *application.Menu {
	m := app.Menu.New()
	own := m.AddSubmenu("Agent Office")
	if runtime.GOOS == "darwin" {
		own.AddRole(application.About)
		own.Add("Check for Updates…").OnClick(func(*application.Context) { checkForUpdates() })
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
		own.AddSeparator()
		own.AddRole(application.Quit)
	}
	m.AddRole(application.EditMenu)
	m.AddRole(application.WindowMenu)
	return m
}
