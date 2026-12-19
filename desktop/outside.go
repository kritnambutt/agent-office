package main

import (
	"log"
	"net/url"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The window is the harness and only the harness. The Agent Office (the 3D office and its 2D view)
// and other sites open in the computer's browser: the page asks for that with one message through
// the window's script bridge (src/client/shared/outside.ts), and the app opens the URL.

// openPrefix starts the message a page sends to open a URL in the browser.
const openPrefix = "hive-deck:open:"

// focusMessage is what a page sends to bring the app's window to the front: after a sign-in in the
// browser has come back (Settings › Sign-ins), so the person lands back in the app.
const focusMessage = "hive-deck:focus"

// officeAt is where the office is listening (scheme://host:port), once it says it's ready.
var officeAt struct {
	sync.Mutex
	origin string
}

func setOffice(ready string) {
	u, err := url.Parse(ready)
	if err != nil {
		return
	}
	officeAt.Lock()
	officeAt.origin = u.Scheme + "://" + u.Host
	officeAt.Unlock()
}

func officeOrigin() string {
	officeAt.Lock()
	defer officeAt.Unlock()
	return officeAt.origin
}

// toOpen is the URL a message asks for, if it's one to open: a web page (http or https), asked for
// by the office's own page in the window's main frame.
func toOpen(message string, from *application.OriginInfo, office string) (string, bool) {
	raw, ok := strings.CutPrefix(message, openPrefix)
	if !ok || office == "" || from == nil || !from.IsMainFrame || !sameOrigin(from.Origin, office) {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	return u.String(), true
}

// wantsFocus says whether message asks for the window to come to the front, from the office's own
// page in the window's main frame.
func wantsFocus(message string, from *application.OriginInfo, office string) bool {
	return message == focusMessage && office != "" && from != nil && from.IsMainFrame && sameOrigin(from.Origin, office)
}

func sameOrigin(page, office string) bool {
	u, err := url.Parse(page)
	return err == nil && u.Scheme+"://"+u.Host == office
}

// onMessage is the app's RawMessageHandler.
func onMessage(app func() *application.App) func(application.Window, string, *application.OriginInfo) {
	return func(w application.Window, message string, from *application.OriginInfo) {
		if wantsFocus(message, from, officeOrigin()) {
			if w != nil {
				w.UnMinimise()
				w.Show()
				w.Focus()
			}
			return
		}
		if wantsFolders(message, from, officeOrigin()) {
			pickFolders(app(), w)
			return
		}
		if wantsFiles(message, from, officeOrigin()) {
			pickFiles(app(), w)
			return
		}
		u, ok := toOpen(message, from, officeOrigin())
		if !ok {
			return
		}
		if err := app().Browser.OpenURL(u); err != nil {
			log.Printf("opening %s in the browser: %v", u, err)
		}
	}
}
