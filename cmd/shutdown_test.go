//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestServerExit(t *testing.T) {
	if os.Getenv("GO_TEST_RUSTDESK_COMMAND") == "1" {
		os.Args = []string{os.Args[0], "--config", "test.yaml"}
		main()
		return
	}
	for _, tc := range []struct {
		name      string
		stop      os.Signal
		force     bool
		wantError string
	}{
		{name: "SIGTERM", stop: syscall.SIGTERM},
		{name: "SIGINT", stop: syscall.SIGINT},
		{name: "forced shutdown", stop: syscall.SIGTERM, force: true, wantError: "HTTP shutdown interrupted"},
		{name: "occupied port", wantError: "net.Listen error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			addr := l.Addr().String()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := commandProcess(t, ctx, addr)
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			if tc.stop != nil {
				l.Close()
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					cmd.Wait()
				}
				if t.Failed() {
					t.Log(output.String())
				}
			}()

			if tc.stop != nil {
				finish := startHeartbeat(t, ctx, addr)
				if err := cmd.Process.Signal(tc.stop); err != nil {
					t.Fatal(err)
				}
				waitForListener(t, ctx, addr, false)
				if tc.force {
					if err := cmd.Process.Signal(syscall.SIGUSR2); err != nil {
						t.Fatal(err)
					}
				} else {
					finish()
				}
			}

			err = cmd.Wait()
			if tc.wantError == "" {
				if err != nil || bytes.Contains(output.Bytes(), []byte("Usage:")) {
					t.Fatalf("shutdown: %v", err)
				}
				return
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !bytes.Contains(output.Bytes(), []byte(tc.wantError)) {
				t.Fatalf("expected exit 1 with %q, got %v", tc.wantError, err)
			}
		})
	}
}

// Wait for 100 Continue so the handler is reading the body when signaled.
// The caller can then complete the request or leave it pending during forced shutdown.
func startHeartbeat(t *testing.T, ctx context.Context, addr string) func() {
	t.Helper()
	conn := waitForListener(t, ctx, addr, true)
	t.Cleanup(func() { conn.Close() })
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	const headers = "POST /api/heartbeat HTTP/1.1\r\nHost: localhost\r\n" +
		"Expect: 100-continue\r\nContent-Length: 2\r\nConnection: close\r\n\r\n"
	if _, err := io.WriteString(conn, headers); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, nil)
	if err != nil || res.StatusCode != http.StatusContinue {
		t.Fatalf("waiting for heartbeat handler: %v, %v", res, err)
	}
	res.Body.Close()
	return func() {
		t.Helper()
		if _, err := io.WriteString(conn, "{}"); err != nil {
			t.Fatal(err)
		}
		res, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK || string(body) != "{}" {
			t.Fatalf("interrupted heartbeat: HTTP %d, %q, %v", res.StatusCode, body, err)
		}
	}
}

func waitForListener(t *testing.T, ctx context.Context, addr string, open bool) net.Conn {
	t.Helper()
	for {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		switch {
		case open && err == nil:
			return conn
		case !open && errors.Is(err, syscall.ECONNREFUSED):
			return nil
		case err == nil:
			conn.Close()
		case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET):
			// A dial racing listener shutdown may be reset before the port refuses connections.
		default:
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
