//go:build !windows

package http

import (
	"github.com/fvbock/endless"
	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
)

func Run(g *gin.Engine, cfg config.Gin) error {
	server := endless.NewServer(cfg.ApiAddr, g)
	server.Server = *newHTTPServer(g, cfg)
	return server.ListenAndServe()
}
