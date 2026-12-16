// Package web is the browser client the office serves, built into the binary. `make build-go`
// copies the built client (dist/public, from `pnpm run build`) into public/ before compiling; a
// binary built without it serves dist/public from disk instead (see httpapi.FindPublic).
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:public
var files embed.FS

// Public is the embedded client, or nil when this binary was built without one.
func Public() fs.FS {
	sub, err := fs.Sub(files, "public")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil
	}
	return sub
}
