package web

import (
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// OfficeView replaces only the signed-in 3D entry point and its own hashed assets.
// An operator mounts a trusted web release explicitly. There is no background fetch.
func OfficeView(base fs.FS, dir string) (fs.FS, error) {
	if dir == "" {
		return base, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	view := root.FS()
	html, err := fs.ReadFile(view, "index.html")
	if err != nil || !strings.Contains(string(html), "/assets/office-3d/") {
		root.Close()
		return nil, fmt.Errorf("missing or invalid Agent Office web bundle in %q", dir)
	}
	return officeFiles{base, view}, nil
}

type officeFiles struct{ base, view fs.FS }

func (f officeFiles) Open(name string) (fs.File, error) {
	if name == "index.html" || strings.HasPrefix(name, "assets/office-3d/") {
		return f.view.Open(name)
	}
	return f.base.Open(name)
}
