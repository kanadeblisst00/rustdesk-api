package service

import (
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

// OwnerScope is selected by the route. Its zero value cannot read or mutate any row.
type OwnerScope struct {
	userID  uint
	managed bool
}

func OwnedBy(userID uint) OwnerScope { return OwnerScope{userID: userID} }

// Managed allows the admin routes to select one user or all users.
func Managed(filter uint) OwnerScope { return OwnerScope{userID: filter, managed: true} }
func (scope OwnerScope) apply(q *gorm.DB) *gorm.DB {
	if scope.userID != 0 {
		return q.Where("user_id = ?", scope.userID)
	}
	if !scope.managed {
		return q.Where("1 = 0")
	}
	return q
}

func readPage[T any](query *gorm.DB, page, size uint, rows *[]T) (model.Pagination, error) {
	page, size = NormalizePagination(page, size)
	meta := model.Pagination{Page: int64(page), PageSize: int64(size)}
	// Count may rewrite the projection and ordering. Keep Find on the original query.
	if err := query.Session(&gorm.Session{}).Count(&meta.Total).Error; err != nil {
		return meta, err
	}
	err := query.Scopes(Paginate(page, size)).Find(rows).Error
	return meta, err
}
