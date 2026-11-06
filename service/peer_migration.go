package service

import (
	"fmt"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

// MigratePeerIdentity must run in the version migration transaction. Conflicting
// records can have different owners and sessions, so never pick a winner here.
func MigratePeerIdentity(tx *gorm.DB) error {
	if tx.Migrator().HasTable(&model.Peer{}) {
		// SQLite's version migration already holds the database write lock.
		// PostgreSQL also needs to exclude writes between validation and DDL.
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("LOCK TABLE peers IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				return err
			}
		}
		var duplicates int64
		if err := tx.Raw("SELECT COUNT(*) FROM (SELECT id FROM peers GROUP BY id HAVING COUNT(*) > 1) AS duplicate_ids").Scan(&duplicates).Error; err != nil {
			return err
		}
		if duplicates != 0 {
			return fmt.Errorf("peers contains %d duplicate device ID groups; resolve their identities and ownership before retrying (SELECT id, COUNT(*) FROM peers GROUP BY id HAVING COUNT(*) > 1); no devices were merged or deleted", duplicates)
		}
	}
	if err := tx.AutoMigrate(&model.Peer{}); err != nil {
		return err
	}
	if tx.Migrator().HasIndex(&model.Peer{}, "idx_peers_id") {
		return tx.Migrator().DropIndex(&model.Peer{}, "idx_peers_id")
	}
	return nil
}
