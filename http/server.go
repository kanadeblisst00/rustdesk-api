package http

import (
	"net/http"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/config"
)

func newHTTPServer(handler http.Handler, cfg config.Gin) *http.Server {
	c := cfg
	positive := func(value, fallback time.Duration) time.Duration {
		if value > 0 {
			return value
		}
		return fallback
	}
	return &http.Server{
		Addr: cfg.ApiAddr, Handler: handler,
		ReadHeaderTimeout: positive(c.ReadHeaderTimeout, 10*time.Second),
		ReadTimeout:       positive(c.ReadTimeout, 30*time.Second),
		WriteTimeout:      positive(c.WriteTimeout, time.Minute),
		IdleTimeout:       positive(c.IdleTimeout, 2*time.Minute),
	}
}
