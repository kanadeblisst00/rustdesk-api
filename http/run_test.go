//go:build !windows

package http

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestShutdownTimeout(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	}))
	defer srv.Close()
	defer close(release)
	done := make(chan error, 1)
	go func() {
		resp, err := srv.Client().Get(srv.URL)
		if resp != nil {
			resp.Body.Close()
		}
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("request exited early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	if err := shutdownHTTP(srv.Config, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown lost its timeout: %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("interrupted request unexpectedly succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("connection still open after forced shutdown")
	}
}
