package service

import (
	"context"
	"slices"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

type LoginLogService struct {
	db *gorm.DB
}

func (s *LoginLogService) List(ctx context.Context, scope OwnerScope, page, size uint) (*model.LoginLogList, error) {
	q := scope.apply(s.db.WithContext(ctx).Model(&model.LoginLog{}))
	if !scope.managed {
		q = q.Where("is_deleted = ?", model.IsDeletedNo)
	}
	q = q.Order("id DESC")
	res := &model.LoginLogList{}
	var err error
	res.Pagination, err = readPage(q, page, size, &res.LoginLogs)
	return res, err
}

func (s *LoginLogService) Delete(ctx context.Context, scope OwnerScope, id uint) error {
	return s.remove(ctx, scope, []uint{id}, true)
}
func (s *LoginLogService) BatchDelete(ctx context.Context, scope OwnerScope, ids []uint) error {
	return s.remove(ctx, scope, ids, false)
}
func (s *LoginLogService) remove(ctx context.Context, scope OwnerScope, ids []uint, single bool) error {
	if len(ids) == 0 {
		return gorm.ErrRecordNotFound
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for batch := range slices.Chunk(ids, 500) {
			q := scope.apply(tx.Model(&model.LoginLog{})).Where("id IN ?", batch)
			var result *gorm.DB
			if scope.managed {
				result = q.Delete(&model.LoginLog{})
			} else {
				result = q.Where("is_deleted = ?", model.IsDeletedNo).Update("is_deleted", model.IsDeletedYes)
			}
			if result.Error != nil {
				return result.Error
			}
			if single && result.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
		}
		return nil
	})
}
