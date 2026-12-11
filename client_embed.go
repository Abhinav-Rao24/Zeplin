//go:build embed_client

package main

import (
	"embed"
	"io/fs"
)

//go:embed all:client
var embeddedClientFS embed.FS

func getClientFS() fs.FS {
	sub, err := fs.Sub(embeddedClientFS, "client")
	if err != nil {
		return nil
	}
	return sub
}
