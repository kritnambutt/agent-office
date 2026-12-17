package httpapi

// Routes is every HTTP route the Go office answers so far, in the order they're tried, as in
// src/server/http/routes/index.ts. The public ones are tried first, then the sign-in check, then
// the rest; the last one answers every path left with the client bundle, or a 404.
// Still to come with the parts they belong to: the 3D office's files (wall pictures, the
// whiteboard, the bookshelf) with step 17, and service forwards and tunnels with the tunnel.
var Routes = []Route{
	// Anyone.
	loginRoute,
	loginOptionsRoute,
	joinRoute,
	claimableRoute,
	claimRoute,
	linkRoute,
	logoutRoute,
	healthRoute,
	assetsRoute,
	page([]string{"/login", "/login.html"}, "login.html", true),
	page([]string{"/claim", "/claim.html"}, "claim.html", true),
	page([]string{"/join", "/join.html"}, "join.html", true),
	page([]string{"/favicon.svg"}, "favicon.svg", true),
	// Signed in.
	whoamiRoute,
	modelsRoute,
	replayRoute,
	spendRoute,
	agySwarmsRoute,
	githubRoute,
	changedFileRoute,
	searchRoute,
	imageRoute,
	whiteboardFileRoute,
	docsRoute,
	termDropRoute,
	page([]string{"/", "/index.html"}, "index.html", false),
	// The 2D view: the workers, their terminals and the boards, without the 3D office.
	page([]string{"/lite", "/lite.html"}, "lite.html", false),
	// The harness: every session, its terminal and a box to start new work (harness/index.ts).
	page([]string{"/harness", "/harness.html"}, "harness.html", false),
	// What a worker did, event by event (replay.ts): the Go office's event log.
	page([]string{"/replay", "/replay.html"}, "replay.html", false),
	bundleRoute,
}
