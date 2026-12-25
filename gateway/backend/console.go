//go:build console

package main

import (
	"io/fs"
	"metergate"
	"net/http"

	"github.com/gin-gonic/gin"
)

func init() {
	mountUI = func(g *gin.Engine) {
		root, e := fs.Sub(metergate.Console, "frontend/dist")
		check(e)
		g.StaticFS("/console", http.FS(root))
	}
}
