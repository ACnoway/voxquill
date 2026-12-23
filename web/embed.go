// Package web embeds the Vue production build in the server binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var build embed.FS

func Assets() fs.FS {
	files, err := fs.Sub(build, "dist")
	if err != nil {
		panic(err)
	}
	return files
}
