package server

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed web/settings_rtx.html web/remote.html web/info.json web/assets/*
var webFS embed.FS

func embeddedAssetsHandler() http.Handler {
	sub, err := fs.Sub(webFS, "web/assets")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileSrv := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		fileSrv.ServeHTTP(w, r)
	})
}

func readEmbeddedWebFile(name string) []byte {
	data, err := webFS.ReadFile("web/" + name)
	if err != nil {
		return nil
	}
	return data
}

// EmbeddedAsset returns the raw bytes of a bundled file under web/assets/.
func EmbeddedAsset(name string) []byte {
	data, err := webFS.ReadFile("web/assets/" + name)
	if err != nil {
		return nil
	}
	return data
}
