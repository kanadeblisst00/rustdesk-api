package service

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestAuditReceipts(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() { DB = previousDB })
	dsn := filepath.Join(t.TempDir(), "audit.sqlite") + "?_busy_timeout=5000"
	open := func() *gorm.DB {
		t.Helper()
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatal(err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		return db
	}
	DB = open()
	if err := DB.AutoMigrate(&model.AuditConn{}, &model.AuditFile{}, &model.AuditReceipt{}); err != nil {
		t.Fatal(err)
	}

	audit := &AuditService{}
	record := func(nonce, payload string) error {
		return audit.RecordAuditFile(&model.AuditFile{PeerId: "device-a", Uuid: "uuid-a"}, nonce, []byte(payload))
	}
	const attempts = 8
	results := make(chan error, attempts)
	var wait sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			results <- record("nonce-1", "report-1")
		}()
	}
	wait.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	count := func(row any, want int64) {
		t.Helper()
		var n int64
		if err := DB.Model(row).Count(&n).Error; err != nil || n != want {
			t.Fatalf("%T count = %d, want %d, error %v", row, n, want, err)
		}
	}
	count(&model.AuditFile{}, 1)
	count(&model.AuditReceipt{}, 1)

	sqlDB, err := DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	DB = open()
	if err := record("nonce-1", "report-1"); err != nil {
		t.Fatal(err)
	}
	if err := record("nonce-1", "modified-report"); !errors.Is(err, ErrAuditNonceConflict) {
		t.Fatalf("reusing a nonce for different content returned %v", err)
	}
	count(&model.AuditFile{}, 1)
	count(&model.AuditReceipt{}, 1)

	if err := DB.Exec("CREATE TRIGGER fail_audit BEFORE INSERT ON audit_files BEGIN SELECT RAISE(ABORT, 'simulated write failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := record("nonce-2", "report-2"); err == nil {
		t.Fatal("audit write failure was acknowledged")
	}
	count(&model.AuditReceipt{}, 1)
	if err := DB.Exec("DROP TRIGGER fail_audit").Error; err != nil {
		t.Fatal(err)
	}
	if err := record("nonce-2", "report-2"); err != nil {
		t.Fatal(err)
	}
	count(&model.AuditReceipt{}, 2)
	count(&model.AuditFile{}, 2)

	if err := DB.Create(&model.AuditReceipt{
		Digest: "expired", ClaimID: "test", PayloadHash: "test",
		CreatedAt: time.Now().Add(-25 * time.Hour),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := audit.PruneAuditReceipts(context.Background(), time.Now().Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	count(&model.AuditReceipt{}, 2)
	count(&model.AuditFile{}, 2)
}
