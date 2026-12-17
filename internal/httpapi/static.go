package httpapi

import (
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var mime = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".ico":         "image/x-icon",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".woff2":       "font/woff2",
	".wasm":        "application/wasm",
	".mp3":         "audio/mpeg",
	".ogg":         "audio/ogg",
	".glb":         "model/gltf-binary",
}

// FindPublic is the client bundle on disk: dist/public next to the binary's checkout or in the
// folder the office was started from. Used when the binary has no client built in.
func FindPublic(cwd string) (fs.FS, string) {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		exe, _ = filepath.EvalSymlinks(exe)
		for d := filepath.Dir(exe); ; d = filepath.Dir(d) {
			candidates = append(candidates, filepath.Join(d, "dist", "public"))
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	candidates = append(candidates, filepath.Join(cwd, "dist", "public"))
	for _, c := range candidates {
		if st, err := os.Stat(filepath.Join(c, "index.html")); err == nil && !st.IsDir() {
			return os.DirFS(c), c
		}
	}
	return nil, ""
}

// publicFile is a file of the bundle by its URL path, or "" when it's missing, a folder, or outside it.
func publicFile(fsys fs.FS, p string) string {
	name := strings.TrimPrefix(path.Clean("/"+p), "/")
	if name == "" {
		return ""
	}
	st, err := fs.Stat(fsys, name)
	if err != nil || !st.Mode().IsRegular() {
		return ""
	}
	return name
}

// serveFile sends a file of the bundle; cache: it never changes (hashed asset names).
func serveFile(w http.ResponseWriter, fsys fs.FS, name string, cache bool) {
	f, err := fsys.Open(name)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	h := w.Header()
	ct := mime[path.Ext(name)]
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	if cache {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-store")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	io.Copy(w, f)
}
