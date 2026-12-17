// The Agent Office desktop app: a window on the harness, with the office running behind it. It
// starts the agent-office binary (beside it in the .app, or on the PATH a login shell gives) on a
// free port, opens /harness signed in once the office says it's ready, starts it again if it
// dies, and stops it, workers and all, when the app quits. See docs/desktop.md.
package main

import (
	"fmt"
	"html"
	"log"
	"os"
	"time"

	"github.com/kritnambutt/agent-office/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// page is what the window shows while the office isn't there to show, in the harness's plain look.
func page(title, body string) string {
	return fmt.Sprintf(`<!doctype html><meta charset="utf-8"><meta name="color-scheme" content="light dark"><style>
body{margin:0;height:100vh;display:grid;place-items:center;background:#fff;color:#1d1d1f;font:14px/1.5 -apple-system,BlinkMacSystemFont,'Segoe UI',system-ui,sans-serif;text-align:center}
h1{font-size:20px;font-weight:600;margin:0 0 6px}p{margin:0;color:#8a8a90;max-width:420px}
@media (prefers-color-scheme:dark){body{background:#171717;color:#ececec}p{color:#85858b}}
</style><div><h1>%s</h1><p>%s</p></div>`, html.EscapeString(title), html.EscapeString(body))
}

func main() {
	env := desktop.LoginEnv()
	bin := desktop.Binary(env)

	app := application.New(application.Options{
		Name:        "Agent Office",
		Description: "Run and watch your coding agents",
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Agent Office",
		Width:     1360,
		Height:    860,
		MinWidth:  760,
		MinHeight: 520,
		HTML:      page("Starting the office…", "Your sessions open here in a moment."),
	})
	show := func(fn func()) { application.InvokeAsync(fn) }

	if bin == "" {
		win.SetHTML(page("agent-office isn't installed", "Put the agent-office binary next to this app, or on your PATH, and open the app again."))
	} else {
		// Once the app (and so the window) is up, so the first SetURL has a page to go to.
		var office *desktop.Office
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			var err error
			office, err = desktop.Start(desktop.Options{
				Binary: bin,
				Args:   os.Args[1:],
				Env:    env,
				Ready:  func(url string) { show(func() { win.SetURL(url) }) },
				Down: func(why string) {
					log.Print(why)
					show(func() { win.SetHTML(page("The office stopped", why+". Starting it again…")) })
				},
			})
			if err != nil {
				show(func() { win.SetHTML(page("The office didn't start", err.Error())) })
			}
		})
		// Quitting the app ends the office, as Ctrl+C in its terminal would.
		app.OnShutdown(func() {
			if office != nil {
				office.Stop(15 * time.Second)
			}
		})
	}
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
