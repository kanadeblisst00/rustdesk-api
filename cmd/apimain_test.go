package main

import (
	"io"
	"log"
	"strings"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/config"
)

func TestOpenDatabaseRejectsInvalidConfiguration(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	cfg := &config.Config{Gorm: config.Gorm{Type: "unsupported"}}
	if db, err := openDatabase(cfg, logger); db != nil || err == nil || !strings.Contains(err.Error(), "unsupported gorm.type") {
		t.Fatalf("unsupported database type returned database=%t, error=%v", db != nil, err)
	}

	cfg.Gorm.Type = config.TypePostgresql
	cfg.Postgresql = config.Postgresql{Host: "127.0.0.1", Port: "invalid", Sslmode: "disable"}
	if db, err := openDatabase(cfg, logger); db != nil || err == nil || !strings.Contains(err.Error(), "open postgresql database") {
		t.Fatalf("invalid PostgreSQL configuration returned database=%t, error=%v", db != nil, err)
	}
}
