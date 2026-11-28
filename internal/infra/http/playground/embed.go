// Package playground embeds the static web UI assets for the interactive rate-limiter playground.
package playground

import (
	"embed"
	"io/fs"
)

//go:embed assets
var embeddedAssets embed.FS

// AssetsFS returns the embedded playground static assets rooted at the assets directory.
func AssetsFS() (fs.FS, error) {
	return fs.Sub(embeddedAssets, "assets")
}
