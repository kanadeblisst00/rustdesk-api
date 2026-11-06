package http

import (
	"net/http"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/global"
)

func newHTTPServer(handler http.Handler, addr string) *http.Server {
	c := global.Config.Gin
	positive := func(value, fallback time.Duration) time.Duration {
		if value > 0 {
			return value
		}
		return fallback
	}
	return &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: positive(c.ReadHeaderTimeout, 10*time.Second),
		ReadTimeout:       positive(c.ReadTimeout, 30*time.Second),
		WriteTimeout:      positive(c.WriteTimeout, time.Minute),
		IdleTimeout:       positive(c.IdleTimeout, 2*time.Minute),
	}
}
