//go:build !embed_client

package main

import (
	"io/fs"
	"os"
)

func getClientFS() fs.FS {
	if _, err := os.Stat("client/index.html"); err == nil {
		return os.DirFS("client")
	}
	return nil
}
