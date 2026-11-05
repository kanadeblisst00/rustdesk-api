package main

import (
	"fmt"
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/sirupsen/logrus"
	"golang.org/x/text/language"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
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

func TestDatabaseMigrationAuditReceipts(t *testing.T) {
	prevDB, prevConfig, prevLogger, prevLocalizer := global.DB, global.Config, global.Logger, global.Localizer
	t.Cleanup(func() {
		global.DB, global.Config, global.Logger, global.Localizer = prevDB, prevConfig, prevLogger, prevLocalizer
	})
	global.Config.Gorm.Type = config.TypeSqlite
	global.Logger = logrus.New()
	global.Logger.SetOutput(io.Discard)
	global.Localizer = func(string) *i18n.Localizer { return i18n.NewLocalizer(i18n.NewBundle(language.English), "en") }

	for _, from := range []uint{0, 265, 266} {
		t.Run(fmt.Sprint(from), func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "migration.sqlite")), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			global.DB = db
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = sqlDB.Close() })
			if err := db.AutoMigrate(&model.Version{}, &model.AuditFile{}); err != nil {
				t.Fatal(err)
			}
			if from != 0 {
				if err := db.Create(&model.Version{Version: from}).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Create(&model.AuditFile{PeerId: "previous-audit"}).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Exec("CREATE TABLE peers (row_id integer PRIMARY KEY, id text, uuid text, user_id integer NOT NULL DEFAULT 0)").Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Exec("INSERT INTO peers (row_id, id, uuid, user_id) VALUES (1, 'existing-peer', 'existing-uuid', 42)").Error; err != nil {
					t.Fatal(err)
				}
			}

			if err := db.Exec("CREATE TRIGGER fail_version BEFORE INSERT ON versions BEGIN SELECT RAISE(ABORT, 'simulated migration failure'); END").Error; err != nil {
				t.Fatal(err)
			}
			if err := DatabaseAutoUpdate(); err == nil {
				t.Fatal("migration reported success after version insert failed")
			}
			var newest model.Version
			if err := db.Last(&newest).Error; from == 0 && err != gorm.ErrRecordNotFound || from != 0 && err != nil {
				t.Fatalf("reading original version after rollback: %v", err)
			}
			if newest.Version != from {
				t.Fatalf("failed migration recorded version %d", newest.Version)
			}
			var users int64
			if err := db.Model(&model.User{}).Count(&users).Error; err != nil || users != 0 {
				t.Fatalf("failed bootstrap left %d users, error %v", users, err)
			}

			if err := db.Exec("DROP TRIGGER fail_version").Error; err != nil {
				t.Fatal(err)
			}
			if err := DatabaseAutoUpdate(); err != nil {
				t.Fatal(err)
			}
			newest = model.Version{}
			if err := db.Last(&newest).Error; err != nil || newest.Version != DatabaseVersion {
				t.Fatalf("version after retry = %d, error %v", newest.Version, err)
			}
			if !db.Migrator().HasTable(&model.AuditReceipt{}) {
				t.Fatal("migration did not create the audit receipt table")
			}
			if from != 0 {
				if err := db.Where("peer_id = ?", "previous-audit").First(&model.AuditFile{}).Error; err != nil {
					t.Fatalf("previous audit was not preserved: %v", err)
				}
				var peer model.Peer
				if err := db.First(&peer, "row_id = ?", 1).Error; err != nil || peer.UserId != 42 || peer.SessionBound {
					t.Fatalf("legacy device owner changed during migration: %+v, %v", peer, err)
				}
				if !db.Migrator().HasIndex(&model.UserToken{}, "idx_user_tokens_device_expiry") {
					t.Fatal("missing device session index after upgrade")
				}
			} else {
				var admin model.User
				if err := db.Where("username = ?", "admin").First(&admin).Error; err != nil || admin.IsAdmin == nil || !*admin.IsAdmin {
					t.Fatalf("bootstrap did not persist an administrator: %v", err)
				}
			}
		})
	}
}
