package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func commandProcess(t *testing.T, ctx context.Context, addr string) *exec.Cmd {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"data", "resources/i18n", "resources/templates"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := "gorm:\n  type: sqlite\nlogger:\n  level: error\nlang: en\n" +
		"gin:\n  resources-path: resources\n  mode: release\n  api-addr: " + addr + "\n"
	if err := os.WriteFile(filepath.Join(dir, "test.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "resources/templates/test.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	testName, _, _ := strings.Cut(t.Name(), "/")
	command := exec.CommandContext(ctx, exe, "-test.run=^"+testName+"$")
	command.Dir = dir
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "RUSTDESK_API_") || strings.HasPrefix(entry, "ENDLESS_") || strings.HasPrefix(entry, "GO_TEST_RUSTDESK_COMMAND=") {
			continue
		}
		command.Env = append(command.Env, entry)
	}
	command.Env = append(command.Env, "GO_TEST_RUSTDESK_COMMAND=1")
	return command
}

// Run the Cobra lifecycle in a child process. The database uses a relative
// path and the command installs process-wide configuration and logging.
func TestCommandInitialization(t *testing.T) {
	if os.Getenv("GO_TEST_RUSTDESK_COMMAND") != "1" {
		command := commandProcess(t, context.Background(), "127.0.0.1:0")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("command initialization: %v\n%s", err, output)
		}
		return
	}
	a := &application{}
	rootCmd := a.command()
	a.ConfigPath = "test.yaml"
	if err := rootCmd.PersistentPreRunE(rootCmd, nil); err != nil {
		t.Fatal(err)
	}
	db, err := a.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"reset-admin-pwd", "test-admin-reset"}, {"reset-pwd", "1", "test-user-reset"}} {
		rootCmd.SetArgs(append([]string{"--config", "test.yaml"}, args...))
		if err := rootCmd.Execute(); err != nil {
			t.Fatal(err)
		}
		db, err := a.DB.DB()
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Services.UserService.InfoByUsernamePassword(context.Background(), "admin", args[len(args)-1]); got.Id != 1 {
			t.Fatalf("%s did not update the administrator", args[0])
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
