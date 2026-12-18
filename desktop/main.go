// The Hive Deck desktop app: a window on the harness, with the office running behind it; the Agent
// Office itself opens in the browser (outside.go). It starts the agent-office binary (beside it in the .app, or on the PATH a login shell gives) on a
// free port, opens /harness signed in once the office says it's ready, starts it again if it
// dies, and stops it, workers and all, when the app quits. See docs/desktop.md.
package main

import (
	_ "embed"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/kritnambutt/hive-deck/internal/desktop"
	"github.com/kritnambutt/hive-deck/internal/version"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

//go:embed icons/HiveDeck.png
var appIcon []byte

// page is what the window shows while the office isn't there to show, in the harness's plain look.
func page(title, body string) string {
	return fmt.Sprintf(`<!doctype html><meta charset="utf-8"><meta name="color-scheme" content="light dark"><style>
body{margin:0;height:100vh;display:grid;place-items:center;background:#fff;color:#1d1d1f;font:14px/1.5 -apple-system,BlinkMacSystemFont,'Segoe UI',system-ui,sans-serif;text-align:center}
h1{font-size:20px;font-weight:600;margin:0 0 6px}p{margin:0;color:#8a8a90;max-width:420px}
@media (prefers-color-scheme:dark){body{background:#171717;color:#ececec}p{color:#85858b}}
</style><div><h1>%s</h1><p>%s</p></div>`, html.EscapeString(title), html.EscapeString(body))
}

// officeBinary is the office the app runs: the one beside it (a build from a checkout), else the
// one a release build carries, unpacked into the user's cache, else the one on PATH.
func officeBinary(env []string) string {
	if p := desktop.Beside(); p != "" {
		return p
	}
	if len(office) > 0 {
		if cache, err := os.UserCacheDir(); err == nil {
			p, err := desktop.Unpack(office, version.Version, filepath.Join(cache, "agent-office", "desktop"))
			if err == nil {
				return p
			}
			log.Printf("unpacking the office: %v", err)
		}
	}
	return desktop.OnPath(env)
}

func main() {
	// A restart into an update runs this app again as the updater's helper, which swaps the files
	// and relaunches: before anything else, so it doesn't wait on the login shell.
	updater.HandleHelperMode()
	if runtime.GOOS == "linux" && len(os.Args) == 2 && os.Args[1] == "--install-launcher" {
		if err := installLauncher(); err != nil {
			log.Fatal(err)
		}
		return
	}

	env := desktop.LoginEnv()
	bin := officeBinary(env)

	var app *application.App
	app = application.New(application.Options{
		Name:        "Hive Deck",
		Icon:        appIcon,
		Linux:       application.LinuxOptions{ApplicationID: linuxID},
		Description: "Run and watch your coding agents",
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		// The Agent Office and other sites open in the browser (outside.go).
		RawMessageHandler: onMessage(func() *application.App { return app }),
	})
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Hive Deck",
		Width:     1360,
		Height:    860,
		MinWidth:  760,
		MinHeight: 520,
		HTML:      page("Starting Hive Deck…", "Your sessions open here in a moment."),
		// The window only ever shows the office's own pages, so dictation's microphone needs no
		// WebKit prompt at every start: macOS still asks once whether Hive Deck may use it.
		Permissions: map[application.PermissionType]application.Permission{application.PermissionMicrophone: application.PermissionAllow},
	})
	show := func(fn func()) { application.InvokeAsync(fn) }
	app.Menu.Set(menu(app, updates(app), win))

	if bin == "" {
		win.SetHTML(page("agent-office isn't installed", "Put the agent-office binary next to this app, or on your PATH, and open the app again."))
	} else {
		// Once the app (and so the window) is up, so the first SetURL has a page to go to.
		var running *desktop.Office
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			var err error
			running, err = desktop.Start(desktop.Options{
				Binary: bin,
				Args:   os.Args[1:],
				Env:    env,
				Ready: func(url string) {
					setOffice(url)
					show(func() { win.SetURL(url) })
				},
				Down: func(why string) {
					log.Print(why)
					show(func() { win.SetHTML(page("The office stopped", why+". Starting it again…")) })
				},
			})
			if err != nil {
				show(func() { win.SetHTML(page("The office didn't start", err.Error())) })
			}
		})
		// Quitting the app ends the office, as Ctrl+C in its terminal would; quitting to restart
		// into an update hands its workers over to the new office instead.
		app.OnShutdown(func() {
			switch {
			case running == nil:
			case restartingForUpdate(app):
				running.Handover(15 * time.Second)
			default:
				running.Stop(15 * time.Second)
			}
		})
	}
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
