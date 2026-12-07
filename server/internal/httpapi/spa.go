package httpapi

import (
	"io/fs"
	"net/http"
	"strings"
)

// spaHandler serves the built frontend: a file that exists is served as is,
// and any other path gets index.html, so the SPA's own routes survive a reload.
func spaHandler(spa fs.FS) http.Handler {
	files := http.FileServerFS(spa)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name != "" && name != "index.html" {
			if info, err := fs.Stat(spa, name); err == nil && !info.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(spa, "index.html")
		if err != nil {
			http.Error(w, "The frontend isn't built into this binary.", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// index.html names the current asset bundle, so it mustn't be cached.
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}
