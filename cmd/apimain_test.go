package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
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
	prevDB, prevConfig, prevLogger, prevLocalizer, prevJWT := global.DB, global.Config, global.Logger, global.Localizer, global.Jwt
	t.Cleanup(func() {
		global.DB, global.Config, global.Logger, global.Localizer, global.Jwt = prevDB, prevConfig, prevLogger, prevLocalizer, prevJWT
	})
	global.Config.Gorm.Type = config.TypeSqlite
	global.Logger = logrus.New()
	global.Logger.SetOutput(io.Discard)
	global.Localizer = func(string) *i18n.Localizer { return i18n.NewLocalizer(i18n.NewBundle(language.English), "en") }

	for _, from := range []uint{0, 265, 266, 267, 268} {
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

			var oldTokens []string
			if from == 267 {
				global.Jwt = jwt.NewJwt("migration-test-key", time.Hour)
				oldTokens = []string{strings.Repeat("b", 32), global.Jwt.GenerateToken(42), global.Jwt.GenerateToken(99)}
				if err := db.Exec("CREATE TABLE user_tokens (id integer PRIMARY KEY, user_id integer NOT NULL DEFAULT 0, token text NOT NULL DEFAULT '', expired_at integer NOT NULL DEFAULT 0)").Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Exec("CREATE INDEX idx_user_tokens_token ON user_tokens(token)").Error; err != nil {
					t.Fatal(err)
				}
				for i, token := range oldTokens {
					if err := db.Exec("INSERT INTO user_tokens (id, user_id, token, expired_at) VALUES (?, ?, ?, ?)",
						i+1, 42, token, time.Now().Add(2*time.Hour).Unix()).Error; err != nil {
						t.Fatal(err)
					}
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
			if db.Migrator().HasIndex(&model.Peer{}, "uidx_peers_id") {
				t.Fatal("failed migration committed the device unique index")
			}
			if from == 267 {
				var token string
				if err := db.Raw("SELECT token FROM user_tokens WHERE id = 1").Scan(&token).Error; err != nil || token != oldTokens[0] {
					t.Fatal("failed migration changed the old session data or removed its column")
				}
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
			if !db.Migrator().HasIndex(&model.Peer{}, "uidx_peers_id") {
				t.Fatal("migration did not create the device unique index")
			}
			if from == 267 {
				if db.Migrator().HasColumn("user_tokens", "token") {
					t.Fatal("plaintext token column still exists")
				}
				var sessions []model.UserToken
				if err := db.Order("id").Find(&sessions).Error; err != nil || len(sessions) != len(oldTokens) {
					t.Fatalf("unexpected number of migrated sessions or error: %d, %v", len(sessions), err)
				}
				for i, session := range sessions {
					sum := sha256.Sum256([]byte(oldTokens[i]))
					if session.TokenDigest != hex.EncodeToString(sum[:]) || session.Token != "" {
						t.Fatalf("session %d was not converted to a digest", i+1)
					}
				}
				if !sessions[0].LegacyToken || sessions[1].JWTProof == "" || sessions[1].JWTExpiresAt != sessions[1].ExpiredAt ||
					sessions[2].JWTExpiresAt != -1 || sessions[2].JWTProof != "" {
					t.Fatal("legacy or JWT session metadata was migrated incorrectly")
				}
				if err := DatabaseAutoUpdate(); err != nil {
					t.Fatalf("could not restart after migrating sessions: %v", err)
				}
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
