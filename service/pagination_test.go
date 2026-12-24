package service

import (
	"strings"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func TestPaginationBoundsAndMetadata(t *testing.T) {
	db := syncTestDB(t)
	for _, values := range [][2]uint{{0, 0}, {1, 100}, {^uint(0), ^uint(0)}} {
		page, size := NormalizePagination(values[0], values[1])
		if page < 1 || page > MaxPage || size < 1 || size > MaxPageSize {
			t.Fatalf("invalid bounds: %d/%d", page, size)
		}
		sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
			return tx.Scopes(Paginate(values[0], values[1])).Find(&[]model.AddressBook{})
		})
		if !strings.Contains(sql, "LIMIT") || !strings.Contains(sql, "ORDER BY") || strings.Contains(sql, "OFFSET -") {
			t.Fatalf("unbounded or unordered SQL: %s", sql)
		}
		res := (&AddressBookService{db: db}).List(values[0], values[1], nil)
		if res.Page != int64(page) || res.PageSize != int64(size) {
			t.Fatalf("metadata differs from applied pagination: %+v", res)
		}
	}
}
