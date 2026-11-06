//go:build windows

package http

import (
	"github.com/gin-gonic/gin"
)

func Run(g *gin.Engine, addr string) error {
	return newHTTPServer(g, addr).ListenAndServe()
}
