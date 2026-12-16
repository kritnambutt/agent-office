// Package version is the office's version, stamped in at build time from package.json
// (see the Makefile's build-go): go build -ldflags "-X github.com/kritnambutt/agent-office/internal/version.Version=0.1.0".
package version

// Version is "dev" in a build that wasn't stamped.
var Version = "dev"
