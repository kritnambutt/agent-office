package main

import (
	"encoding/json"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Adding projects from the app uses the computer's own folder picker (Finder's on a Mac), not the
// office's built-in one: the harness sends `hive-deck:pick-folders` through the window's script
// bridge (src/client/shared/native-folders.ts), the app shows the picker over the window, and the
// folders chosen go back to the page, which adds each one as a project.

// pickMessage asks for the folder picker.
const pickMessage = "hive-deck:pick-folders"

// readyMessage is what the Wails runtime sends when it has loaded. The office's pages don't load it,
// so the harness sends it itself before it asks for the picker: until then the window holds back
// the script that hands the folders over.
const readyMessage = "wails:runtime:ready"

// picked is what the page hears back: the folders chosen (none when the picker was cancelled), or
// what went wrong.
type picked struct {
	Paths []string `json:"paths"`
	Error string   `json:"error,omitempty"`
}

// wantsFolders says whether message asks for the folder picker, from the office's own page in the
// window's main frame.
func wantsFolders(message string, from *application.OriginInfo, office string) bool {
	return message == pickMessage && office != "" && from != nil && from.IsMainFrame && sameOrigin(from.Origin, office)
}

// pickedJS is the script that hands the page what was picked.
func pickedJS(p picked) string {
	if p.Paths == nil {
		p.Paths = []string{}
	}
	raw, _ := json.Marshal(p)
	return "window.hiveDeckPickedFolders && window.hiveDeckPickedFolders(" + string(raw) + ")"
}

// pickFolders shows the folder picker over w and sends the page what was chosen. It waits for the
// picker on a goroutine of its own, so the window's messages go on meanwhile.
func pickFolders(app *application.App, w application.Window) {
	go func() {
		d := app.Dialog.OpenFile().
			CanChooseFiles(false).
			CanChooseDirectories(true).
			CanCreateDirectories(true).
			ResolvesAliases(true).
			SetTitle("Add projects").
			SetMessage("Choose one or more project folders. Any folder works, with git or without.").
			SetButtonText("Add")
		if w != nil {
			d = d.AttachToWindow(w)
		}
		paths, err := d.PromptForMultipleSelection()
		p := picked{Paths: paths}
		if err != nil {
			log.Printf("folder picker: %v", err)
			p = picked{Error: err.Error()}
		}
		if w != nil {
			w.ExecJS(pickedJS(p))
		}
	}()
}
