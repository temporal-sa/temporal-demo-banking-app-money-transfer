// Package web embeds the built frontend.
//
// The image build copies frontend/dist into spa/ before compiling. Built
// without it, the binary serves the API and a 404 in place of the app.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:spa
var embedded embed.FS

// SPA is the built frontend, with index.html at its root.
func SPA() fs.FS {
	sub, err := fs.Sub(embedded, "spa")
	if err != nil {
		panic(err) // the embed directive guarantees spa/ exists
	}
	return sub
}
