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
