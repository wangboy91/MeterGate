//go:build console

package main

import (
	"embed"
	"github.com/gin-gonic/gin"
	"io/fs"
	"net/http"
)

//go:embed web/dist
var ui embed.FS

func init() {
	mountUI = func(g *gin.Engine) {
		root, e := fs.Sub(ui, "web/dist")
		check(e)
		g.StaticFS("/console", http.FS(root))
	}
}
