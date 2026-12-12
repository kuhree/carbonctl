// Package web is the page a person opens in a browser: one screen of what
// the printer is doing, with the controls the API offers. It is a client of
// the API like any other; this package only hands out its files.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

// AssetPrefix is where the page's files are served. No operation of the API
// lives under it.
const AssetPrefix = "/page/"

//go:embed page
var files embed.FS

// Handler serves the page at / and its files under AssetPrefix.
func Handler() http.Handler {
	assets, err := fs.Sub(files, "page")
	if err != nil {
		panic("web: the embedded page is missing: " + err.Error())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(writer http.ResponseWriter, request *http.Request) {
		http.ServeFileFS(writer, request, assets, "index.html")
	})
	mux.Handle("GET "+AssetPrefix, http.StripPrefix(AssetPrefix, http.FileServerFS(assets)))
	return mux
}
