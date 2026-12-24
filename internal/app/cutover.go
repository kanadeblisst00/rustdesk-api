package app

import (
	"encoding/hex"
	"fmt"
	"regexp"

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
