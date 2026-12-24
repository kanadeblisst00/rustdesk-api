//go:build !windows

package http

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/fvbock/endless"
	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
)

func Run(g *gin.Engine, cfg config.Gin) error {
	server := endless.NewServer(cfg.ApiAddr, g)
	server.Server = *newHTTPServer(g, cfg)

	// Let net/http close the listener and drain connections. Keep the pre-hook
	// blocked until Serve returns so endless cannot also close the listener or
	// force its connection WaitGroup to zero while Serve is waiting on it.
	served := make(chan struct{})
	defer close(served)
	shutdown := make(chan error)
	stop := func() {
		err := shutdownHTTP(&server.Server, endless.DefaultHammerTime)
		select {
		case shutdown <- err:
		case <-served: // ListenAndServe failed independently.
		}
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		if err := server.RegisterSignalHook(endless.PRE_SIGNAL, sig, stop); err != nil {
			return err
		}
	}

	err := server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return <-shutdown
	}
	return err
}

func shutdownHTTP(server *http.Server, grace time.Duration) error {
	// Preserve endless's manual force signal and its optional drain deadline.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGUSR2)
	defer stop()
	if grace >= 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, grace)
		defer cancel()
	}
	if err := server.Shutdown(ctx); err != nil {
		return fmt.Errorf("HTTP shutdown interrupted: %w", errors.Join(err, server.Close()))
	}
	return nil
}
