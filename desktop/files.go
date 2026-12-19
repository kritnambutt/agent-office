package main

import (
	"encoding/json"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The composer's + (attach files) uses the computer's own file picker in the app: the harness sends
// `hive-deck:pick-files` (src/client/shared/native-files.ts), the app shows the picker over the
// window, and the files chosen go back to the page as paths on this computer, which the agent can
// open as they are, with nothing copied. In a browser the page sends the files to the office instead.

// pickFilesMessage asks for the file picker.
const pickFilesMessage = "hive-deck:pick-files"

// wantsFiles says whether message asks for the file picker, from the office's own page in the
// window's main frame.
func wantsFiles(message string, from *application.OriginInfo, office string) bool {
	return message == pickFilesMessage && office != "" && from != nil && from.IsMainFrame && sameOrigin(from.Origin, office)
}

// pickedFilesJS is the script that hands the page the files picked.
func pickedFilesJS(p picked) string {
	if p.Paths == nil {
		p.Paths = []string{}
	}
	raw, _ := json.Marshal(p)
	return "window.hiveDeckPickedFiles && window.hiveDeckPickedFiles(" + string(raw) + ")"
}

// pickFiles shows the file picker over w and sends the page what was chosen, waiting for it on a
// goroutine of its own so the window's messages go on meanwhile.
func pickFiles(app *application.App, w application.Window) {
	go func() {
		d := app.Dialog.OpenFile().
			CanChooseFiles(true).
			CanChooseDirectories(false).
			ResolvesAliases(true).
			SetTitle("Attach files").
			SetButtonText("Attach")
		if w != nil {
			d = d.AttachToWindow(w)
		}
		paths, err := d.PromptForMultipleSelection()
		p := picked{Paths: paths}
		if err != nil {
			log.Printf("file picker: %v", err)
			p = picked{Error: err.Error()}
		}
		if w != nil {
			w.ExecJS(pickedFilesJS(p))
		}
	}()
}
