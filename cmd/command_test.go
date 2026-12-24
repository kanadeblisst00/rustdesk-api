package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/service"
)

// Run the Cobra lifecycle in a child process. The database uses a relative
// path and the command installs process-wide configuration and logging.
func TestCommandInitialization(t *testing.T) {
	if os.Getenv("GO_TEST_RUSTDESK_COMMAND") != "1" {
		dir := t.TempDir()
		for _, name := range []string{"data", "resources/i18n"} {
			if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
				t.Fatal(err)
			}
		}
		cfg := []byte("gorm:\n  type: sqlite\ngin:\n  resources-path: resources\nlogger:\n  level: error\nlang: en\n")
		if err := os.WriteFile(filepath.Join(dir, "test.yaml"), cfg, 0600); err != nil {
			t.Fatal(err)
		}
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		command := exec.Command(exe, "-test.run=^TestCommandInitialization$")
		command.Dir = dir
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "RUSTDESK_API_") && !strings.HasPrefix(entry, "GO_TEST_RUSTDESK_COMMAND=") {
				command.Env = append(command.Env, entry)
			}
		}
		command.Env = append(command.Env, "GO_TEST_RUSTDESK_COMMAND=1")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("command initialization: %v\n%s", err, output)
		}
		return
	}
	global.ConfigPath = "test.yaml"
	if err := rootCmd.PersistentPreRunE(rootCmd, nil); err != nil {
		t.Fatal(err)
	}
	db, err := global.DB.DB()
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
		db, err := global.DB.DB()
		if err != nil {
			t.Fatal(err)
		}
		if got := service.AllService.UserService.InfoByUsernamePassword(context.Background(), "admin", args[len(args)-1]); got.Id != 1 {
			t.Fatalf("%s did not update the administrator", args[0])
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
