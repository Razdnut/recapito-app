// Package webui serves the admin web application built by `npm run build` in web/.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// Only .gitkeep is committed under dist/; `make build` fills it. Embedding the
// directory keeps `go build` working before the web build has run.
//
//go:embed all:dist
var embedded embed.FS

// Built returns the embedded web build.
func Built() fs.FS {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}

// reserved prefixes belong to the API and receivers; an unknown path under
// them must stay a 404, never the app shell, so clients see a real error.
var reserved = []string{"/api/", "/hooks/", "/healthz"}

// csp allows only same-origin scripts and styles: a message that somehow got
// markup into the page still could not run inline script or load remote content.
const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// Handler serves files from root and falls back to index.html for client-side
// routes. It answers 404 for reserved prefixes and a plain notice when the
// build is missing.
func Handler(root fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, p := range reserved {
			if strings.HasPrefix(r.URL.Path, p) || r.URL.Path+"/" == p {
				http.NotFound(w, r)
				return
			}
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Frame-Options", "DENY")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if strings.HasPrefix(name, "assets/") {
			if f, err := root.Open(name); err == nil {
				f.Close()
				// Vite names assets by content hash, so they never change under one name.
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
				http.ServeFileFS(w, r, root, name)
				return
			}
			http.NotFound(w, r)
			return
		}
		if st, err := fs.Stat(root, name); err != nil || st.IsDir() {
			name = "index.html"
		}
		if _, err := fs.Stat(root, name); err != nil {
			http.Error(w, "The web application is not built. Run `make build`.", http.StatusNotFound)
			return
		}
		http.ServeFileFS(w, r, root, name)
	})
}
