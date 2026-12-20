//go:build !agent

// Package nightshift embeds the built SPA; run `npm run build` in web/ before building the server binary.
package nightshift

import (
	"embed"
	"io/fs"
)

//go:embed all:web/dist
var distFS embed.FS

// WebDist returns the embedded web/dist filesystem.
func WebDist() (fs.FS, error) {
	return fs.Sub(distFS, "web/dist")
}
