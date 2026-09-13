// Package webembed embeds the built web UI (web/dist copied to ./dist) into
// the binary. When the directory is absent, Static() returns nil and the
// server falls back to an API-only notice.
package webembed

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Static returns the dist file system, or nil if the UI was not built.
func Static() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil
	}
	return sub
}
