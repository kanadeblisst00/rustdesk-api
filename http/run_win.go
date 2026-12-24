//go:build windows

package http

import (
	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
)

func Run(g *gin.Engine, cfg config.Gin) error {
	return newHTTPServer(g, cfg).ListenAndServe()
}
