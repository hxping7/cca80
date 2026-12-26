// Package web embeds the static web console (web/static) into the binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:static
var embedded embed.FS

// Static returns the embedded static file system rooted at web/static.
func Static() fs.FS {
	sub, err := fs.Sub(embedded, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
