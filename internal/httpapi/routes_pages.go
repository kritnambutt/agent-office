package httpapi

import "net/http"

var healthRoute = Route{Paths: []string{"/api/health"}, Public: true, Handle: func(o *Office, r *Request) {
	Send(r.W, 200, map[string]bool{"ok": true})
}}

var assetsRoute = Route{Prefix: "/assets/", Public: true, Handle: func(o *Office, r *Request) {
	if name := publicFile(o.Public, r.Path); name != "" {
		serveFile(r.W, o.Public, name, true)
		return
	}
	r.W.WriteHeader(http.StatusNotFound)
}}

// page is one of the bundle's own pages, never cached, so a new version is picked up at once.
func page(paths []string, name string, public bool) Route {
	return Route{Paths: paths, Public: public, Handle: func(o *Office, r *Request) { serveFile(r.W, o.Public, name, false) }}
}

// bundleRoute is anything else in the bundle; last, since it answers every path.
var bundleRoute = Route{Prefix: "/", Handle: func(o *Office, r *Request) {
	if name := publicFile(o.Public, r.Path); name != "" {
		serveFile(r.W, o.Public, name, false)
		return
	}
	r.W.Header().Set("Content-Type", "text/plain")
	r.W.WriteHeader(http.StatusNotFound)
	r.W.Write([]byte("Not found"))
}}
