package main

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

func TestDatabasePeerIdentityMigration(t *testing.T) {
	for _, scenario := range []string{"unique", "same UUID", "different UUID", "empty ID"} {
		t.Run(scenario, func(t *testing.T) {
			db := testdb.Open(t)
			previousDB, previousLogger := global.DB, global.Logger
			global.DB, global.Logger = db, logrus.New()
			global.Logger.SetOutput(io.Discard)
			t.Cleanup(func() { global.DB, global.Logger = previousDB, previousLogger })
			if err := db.AutoMigrate(&model.Version{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&model.Version{Version: 268}).Error; err != nil {
				t.Fatal(err)
			}
			// The old schema has an ordinary ID index and no unique constraint.
			for _, sql := range []string{
				"CREATE TABLE peers (row_id integer PRIMARY KEY, id text NOT NULL DEFAULT '', uuid text NOT NULL DEFAULT '', user_id integer NOT NULL DEFAULT 0)",
				"CREATE INDEX idx_peers_id ON peers(id)",
			} {
				if err := db.Exec(sql).Error; err != nil {
					t.Fatal(err)
				}
			}
			type legacyPeer struct {
				RowId  uint
				Id     string
				Uuid   string
				UserId uint
			}
			original := []legacyPeer{{1, "device-a", "uuid-a", 42}, {2, "device-b", "uuid-a", 99}}
			if scenario != "unique" {
				original[1].Id = original[0].Id
			}
			if scenario == "different UUID" {
				original[1].Uuid = "uuid-b"
			}
			if scenario == "empty ID" {
				original[0].Id, original[1].Id = "", ""
			}
			if err := db.Table("peers").Create(&original).Error; err != nil {
				t.Fatal(err)
			}
			if scenario != "unique" {
				err := DatabaseAutoUpdate()
				if err == nil || !strings.Contains(err.Error(), "1 duplicate device ID groups") {
					t.Fatalf("duplicate data did not stop the upgrade with a diagnostic: %v", err)
				}
				var after []legacyPeer
				// Keep the legacy projection explicit: SELECT * would leave a
				// pgx cached result shape that is invalid after adding columns.
				if err := db.Table("peers").Select("row_id", "id", "uuid", "user_id").Order("row_id").Find(&after).Error; err != nil || !reflect.DeepEqual(original, after) {
					t.Fatalf("failed migration modified legacy devices: %+v, %v", after, err)
				}
				var version model.Version
				if err := db.Last(&version).Error; err != nil || version.Version != 268 {
					t.Fatalf("failed migration changed the version: %+v, %v", version, err)
				}
				if db.Migrator().HasIndex(&model.Peer{}, "uidx_peers_id") {
					t.Fatal("failed migration left a unique index")
				}
				// Simulate an operator resolving the ID, preserving both records.
				if err := db.Table("peers").Where("row_id = ?", 2).Update("id", "resolved-id").Error; err != nil {
					t.Fatal(err)
				}
			} else {
				if err := db.Callback().Create().Before("gorm:create").Register("test:fail_version", func(tx *gorm.DB) {
					if tx.Statement.Table == "versions" {
						tx.AddError(errors.New("simulated version write failure"))
					}
				}); err != nil {
					t.Fatal(err)
				}
				if err := DatabaseAutoUpdate(); err == nil || !strings.Contains(err.Error(), "simulated version write failure") {
					t.Fatalf("missing injected failure: %v", err)
				}
				if db.Migrator().HasIndex(&model.Peer{}, "uidx_peers_id") || !db.Migrator().HasIndex(&model.Peer{}, "idx_peers_id") {
					t.Fatal("version failure did not roll back the index change")
				}
				if err := db.Callback().Create().Remove("test:fail_version"); err != nil {
					t.Fatal(err)
				}
			}
			if err := DatabaseAutoUpdate(); err != nil {
				t.Fatalf("migration retry failed: %v", err)
			}
			if err := DatabaseAutoUpdate(); err != nil {
				t.Fatalf("restarting after migration failed: %v", err)
			}
			var version model.Version
			if err := db.Last(&version).Error; err != nil || version.Version != DatabaseVersion {
				t.Fatalf("wrong database version: %+v, %v", version, err)
			}
			var peers []model.Peer
			if err := db.Order("row_id").Find(&peers).Error; err != nil || len(peers) != 2 || peers[0].UserId != 42 || peers[1].UserId != 99 || peers[0].SessionBound || peers[1].SessionBound {
				t.Fatalf("device records or owners changed: %+v, %v", peers, err)
			}
			if !db.Migrator().HasIndex(&model.Peer{}, "uidx_peers_id") || db.Migrator().HasIndex(&model.Peer{}, "idx_peers_id") {
				t.Fatal("ID index was not replaced with the unique index")
			}
			if err := db.Exec("INSERT INTO peers (row_id, id, uuid) VALUES (?, ?, ?)", 3, peers[0].Id, "other-uuid").Error; err == nil {
				t.Fatal("upgraded database accepted a duplicate device ID")
			}
		})
	}
}
