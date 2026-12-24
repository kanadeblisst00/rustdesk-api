package http

import (
	"net"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
)

func TestRunReportsListenFailure(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := Run(gin.New(), config.Gin{ApiAddr: l.Addr().String()}); err == nil {
		t.Fatal("occupied port reported success")
	}
}

func TestServerResourceDefaults(t *testing.T) {
	cfg := config.Gin{ApiAddr: "127.0.0.1:0"}
	s := newHTTPServer(gin.New(), cfg)
	if s.ReadHeaderTimeout <= 0 || s.ReadTimeout <= 0 || s.WriteTimeout <= 0 || s.IdleTimeout <= 0 {
		t.Fatalf("missing server timeouts: %+v", s)
	}
	cfg.ReadTimeout = 123
	if newHTTPServer(gin.New(), cfg).ReadTimeout != 123 {
		t.Fatal("configured timeout ignored")
	}
}
