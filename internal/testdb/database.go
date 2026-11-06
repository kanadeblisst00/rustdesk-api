// Package testdb provides isolated databases for cross-dialect regression tests.
package testdb

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open defaults to SQLite. RUSTDESK_TEST_POSTGRES_DSN enables PostgreSQL, using
// a fresh schema per test and dropping only that schema during cleanup.
func Open(t *testing.T) *gorm.DB {
	t.Helper()
	options := &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), DisableForeignKeyConstraintWhenMigrating: true}
	dsn := os.Getenv("RUSTDESK_TEST_POSTGRES_DSN")
	var db *gorm.DB
	var err error
	if dsn == "" {
		db, err = gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.sqlite")+"?_busy_timeout=5000"), options)
	} else {
		connection, parseErr := pgx.ParseConfig(dsn)
		if parseErr != nil {
			t.Fatal("invalid PostgreSQL test DSN")
		}
		admin := stdlib.OpenDB(*connection)
		t.Cleanup(func() { _ = admin.Close() })
		schema := "test_" + uuid.New().String()
		quoted := pgx.Identifier{schema}.Sanitize()
		if _, err := admin.Exec("CREATE SCHEMA " + quoted); err != nil {
			t.Fatalf("create isolated test schema: %v", err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec("DROP SCHEMA " + quoted + " CASCADE"); err != nil {
				t.Errorf("clean isolated test schema: %v", err)
			}
		})
		connection.RuntimeParams["search_path"] = quoted
		pool := stdlib.OpenDB(*connection)
		t.Cleanup(func() { _ = pool.Close() })
		db, err = gorm.Open(postgres.New(postgres.Config{Conn: pool}), options)
	}
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(8)
	pool.SetMaxIdleConns(8)
	t.Cleanup(func() { _ = pool.Close() })
	t.Logf("database dialect: %s", db.Dialector.Name())
	return db
}
