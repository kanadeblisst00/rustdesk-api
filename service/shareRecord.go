package service

import (
	"context"
	"slices"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

type ShareRecordService struct {
	db *gorm.DB
}

func (srs *ShareRecordService) InfoById(id uint) *model.ShareRecord {
	u := &model.ShareRecord{}
	srs.db.Where("id = ?", id).First(u)
	return u
}

func (srs *ShareRecordService) Create(u *model.ShareRecord) error {
	res := srs.db.Create(u).Error
	return res
}
func (s *ShareRecordService) List(ctx context.Context, scope OwnerScope, page, size uint) (*model.ShareRecordList, error) {
	q := scope.apply(s.db.WithContext(ctx).Model(&model.ShareRecord{}))
	res := &model.ShareRecordList{}
	var err error
	res.Pagination, err = readPage(q, page, size, &res.ShareRecords)
	return res, err
}

func (s *ShareRecordService) Delete(ctx context.Context, scope OwnerScope, id uint) error {
	return s.remove(ctx, scope, []uint{id}, true)
}
func (s *ShareRecordService) BatchDelete(ctx context.Context, scope OwnerScope, ids []uint) error {
	return s.remove(ctx, scope, ids, false)
}
func (s *ShareRecordService) remove(ctx context.Context, scope OwnerScope, ids []uint, single bool) error {
	if len(ids) == 0 {
		return gorm.ErrRecordNotFound
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for batch := range slices.Chunk(ids, 500) {
			q := scope.apply(tx.Model(&model.ShareRecord{})).Where("id IN ?", batch)
			result := q.Delete(&model.ShareRecord{})
			if result.Error != nil {
				return result.Error
			}
			// A duplicate, missing or foreign ID rolls back all previous batches.
			if (single || !scope.managed) && result.RowsAffected != int64(len(batch)) {
				return gorm.ErrRecordNotFound
			}
		}
		return nil
	})
}
