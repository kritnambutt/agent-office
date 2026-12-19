package httpapi

import "github.com/kritnambutt/hive-deck/internal/relay"

// Routes is every HTTP route the Go office answers so far, in the order they're tried. The public ones are tried first, then the sign-in check, then
// the rest; the last one answers every path left with the client bundle, or a 404.
var Routes = []Route{
	// Anyone; the Office API checks its own token.
	officeAPIRoute,
	loginRoute,
	loginOptionsRoute,
	joinRoute,
	claimableRoute,
	claimRoute,
	linkRoute,
	pairUseRoute,
	logoutRoute,
	healthRoute,
	// An artifact shared in public (routes_artifacts.go): anyone with its link.
	publicArtifactRoute,
	assetsRoute,
	page([]string{"/login", "/login.html"}, "login.html", true),
	page([]string{"/claim", "/claim.html"}, "claim.html", true),
	page([]string{"/join", "/join.html"}, "join.html", true),
	page([]string{"/favicon.svg"}, "favicon.svg", true),
	// The 2D view as an app on a phone's home screen: its manifest, icons and service worker.
	page([]string{"/manifest.webmanifest"}, "manifest.webmanifest", true),
	page([]string{"/icon-180.png"}, "icon-180.png", true),
	page([]string{"/icon-192.png"}, "icon-192.png", true),
	page([]string{"/icon-512.png"}, "icon-512.png", true),
	page([]string{"/sw.js"}, "sw.js", true),
	// Signed in.
	whoamiRoute,
	pairRoute,
	phoneRoute,
	agentLoginRoute,
	modelsRoute,
	replayRoute,
	profilesRoute,
	spendRoute,
	agySwarmsRoute,
	githubRoute,
	changedFileRoute,
	conversationRoute,
	workFilesRoute,
	searchRoute,
	forwardsRoute,
	imageRoute,
	whiteboardFileRoute,
	docsRoute,
	termDropRoute,
	attachRoute,
	pushRoute,
	browserRoute,
	browserLiveRoute,
	artifactsRoute,
	artifactPageRoute,
	voiceRoute,
	depsRoute,
	page([]string{"/", "/index.html"}, "index.html", false),
	// The 2D view: the workers, their terminals and the boards, without the 3D office.
	page([]string{"/lite", "/lite.html"}, "lite.html", false),
	// The harness: every session, its terminal and a box to start new work (harness/index.ts).
	page([]string{"/harness", "/harness.html"}, "harness.html", false),
	// What a worker did, event by event (replay.ts): the Go office's event log.
	page([]string{"/replay", "/replay.html"}, "replay.html", false),
	bundleRoute,
}

// forwardsRoute is the web servers the workers are running, for `agent-office tunnel`, which opens
// each one on the computer it runs on.
var forwardsRoute = Route{Method: "GET", Paths: []string{relay.ForwardsPath}, Handle: func(o *Office, r *Request) {
	if o.Forwards == nil {
		Send(r.W, 200, map[string]any{"port": o.Cfg.Port, "items": []any{}})
		return
	}
	Send(r.W, 200, o.Forwards())
}}
