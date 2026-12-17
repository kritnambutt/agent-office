//go:build bundled

package main

import _ "embed"

// office is the agent-office binary for this platform, built into a release build of the app
// (make desktop-release puts it in bundle/), so the app is one file the updater swaps whole.
//
//go:embed bundle/agent-office
var office []byte
