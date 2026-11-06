package http

import (
	"net"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/global"
)

func TestRunReportsListenFailure(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := Run(gin.New(), l.Addr().String()); err == nil {
		t.Fatal("occupied port reported success")
	}
}

func TestServerResourceDefaults(t *testing.T) {
	old := global.Config.Gin
	global.Config.Gin = config.Gin{}
	defer func() { global.Config.Gin = old }()
	s := newHTTPServer(gin.New(), "127.0.0.1:0")
	if s.ReadHeaderTimeout <= 0 || s.ReadTimeout <= 0 || s.WriteTimeout <= 0 || s.IdleTimeout <= 0 {
		t.Fatalf("missing server timeouts: %+v", s)
	}
	global.Config.Gin.ReadTimeout = 123
	if newHTTPServer(gin.New(), "").ReadTimeout != 123 {
		t.Fatal("configured timeout ignored")
	}
}
