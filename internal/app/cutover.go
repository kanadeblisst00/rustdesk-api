package app

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/model"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// Classify stored values without logging individual users or changing credentials.
// An empty password is valid for LDAP and external identities.
func checkLocalPasswords(tx *gorm.DB) error {
	rows, err := tx.Raw("SELECT password FROM users").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	format := regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./a-zA-Z0-9]{53}$`)
	var current, empty, old, unknown int
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return err
		}
		switch {
		case hash == "":
			empty++
		case len(hash) == 32:
			if _, err := hex.DecodeString(hash); err == nil {
				old++
			} else {
				unknown++
			}
		case format.MatchString(hash):
			if _, err := bcrypt.Cost([]byte(hash)); err == nil {
				current++
			} else {
				unknown++
			}
		default:
			unknown++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if old+unknown > 0 {
		return fmt.Errorf("reset unsupported local passwords before upgrade (bcrypt=%d empty=%d legacy=%d unknown=%d)", current, empty, old, unknown)
	}
	return nil
}

// An operator name can differ from its OAuth type. No identity may depend on
// third_type alone, and removing the column must never change account links.
func checkOAuthBindings(tx *gorm.DB) error {
	var conflicts int64
	err := tx.Raw(`SELECT COUNT(*) FROM user_thirds b
 LEFT JOIN users u ON u.id=b.user_id
 WHERE u.id IS NULL OR NULLIF(trim(b.open_id),'') IS NULL
 OR NULLIF(trim(b.op),'') IS NULL OR NULLIF(trim(b.oauth_type),'') IS NULL
 OR (b.third_type<>'' AND b.third_type<>b.oauth_type AND b.third_type<>b.op)
 OR NOT EXISTS (SELECT 1 FROM oauths p WHERE p.op=b.op AND p.oauth_type=b.oauth_type)`).Scan(&conflicts).Error
	if err != nil {
		return err
	}
	if conflicts != 0 {
		return fmt.Errorf("resolve %d inconsistent OAuth bindings before upgrade", conflicts)
	}
	return nil
}

// Validate the whole upgrade before DDL. Version 269 goes straight to 271
// in the same transaction, with no intermediate version visible to readers.
func (a *Runtime) upgradeDatabase(tx *gorm.DB, from uint) error {
	if from < 270 {
		if err := checkLocalPasswords(tx); err != nil {
			return err
		}
		if err := checkOAuthBindings(tx); err != nil {
			return err
		}
	}
	if err := checkSessionMetadata(tx, time.Now().Unix()); err != nil {
		return err
	}

	// Keep login history and expired records. Only session-derived ownership
	// for devices with an expired legacy session can need reconciliation.
	var affected []model.Peer
	if err := tx.Where(`session_bound AND EXISTS (SELECT 1 FROM user_tokens s
 WHERE s.legacy_token AND s.device_id=peers.id AND s.device_uuid=peers.uuid)`).
		Order("row_id").Find(&affected).Error; err != nil {
		return err
	}
	if from < 270 {
		if err := tx.Exec("ALTER TABLE user_thirds DROP COLUMN third_type").Error; err != nil {
			return err
		}
	}
	if err := tx.Exec("ALTER TABLE user_tokens DROP COLUMN legacy_token").Error; err != nil {
		return err
	}
	for i := range affected {
		if err := a.Services.PeerService.ReconcileSessionOwner(tx, &affected[i]); err != nil {
			return err
		}
	}
	return nil
}

func checkSessionMetadata(tx *gorm.DB, now int64) error {
	var active int64
	if err := tx.Model(&model.UserToken{}).Where("legacy_token AND expired_at >= ?", now).Count(&active).Error; err != nil {
		return err
	}
	if active > 0 {
		return fmt.Errorf("wait for expiry or revoke %d active legacy sessions before upgrade", active)
	}
	rows, err := tx.Raw(`SELECT token_digest,jwt_expires_at,jwt_proof,expired_at
 FROM user_tokens WHERE expired_at>=? AND jwt_expires_at>=0`, now).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	invalid := 0
	for rows.Next() {
		var digest, proof string
		var signed, expires int64
		if err := rows.Scan(&digest, &signed, &proof, &expires); err != nil {
			return err
		}
		if !validDigest(digest) || (signed == 0 && proof != "") || (signed > 0 && (expires > signed || !validDigest(proof))) {
			invalid++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if invalid != 0 {
		return fmt.Errorf("invalid digest or JWT metadata for %d unexpired sessions", invalid)
	}
	return nil
}

func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
