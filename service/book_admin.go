package service

import (
	"context"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

// Validate the destination while holding the same lock used by collection
// deletion. The source owner is checked again in the mutation predicate.
func checkDestination(tx *gorm.DB, scope OwnerScope, owner, cid uint) error {
	if !scope.allows(owner) {
		return ErrBookAccess
	}
	if cid == 0 {
		return nil
	}
	if err := lockCollections(tx, cid); err != nil {
		return err
	}
	var count int64
	if err := tx.Model(&model.AddressBookCollection{}).Where("id = ? AND user_id = ?", cid, owner).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return ErrBookParams
	}
	return nil
}
func checkOwner(tx *gorm.DB, scope OwnerScope, record any, pk string, id uint) error {
	var current struct{ UserId uint }
	if err := tx.Model(record).Select("user_id").Where(pk+" = ?", id).Take(&current).Error; err != nil {
		return err
	}
	if !scope.allows(current.UserId) {
		return ErrBookAccess
	}
	return nil
}
func requireRow(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
func (s *AddressBookService) Create(ctx context.Context, scope OwnerScope, row *model.AddressBook) error {
	if !scope.managed {
		row.UserId = scope.userID
	}
	if row.UserId == 0 {
		return ErrBookParams
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := checkDestination(tx, scope, row.UserId, row.CollectionId); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&model.AddressBook{}).Where("user_id = ? AND collection_id = ? AND id = ?", row.UserId, row.CollectionId, row.Id).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return ErrBookExists
		}
		return tx.Create(row).Error
	})
}
func (s *AddressBookService) Update(ctx context.Context, scope OwnerScope, row *model.AddressBook) error {
	if row.RowId == 0 {
		if scope.managed {
			return gorm.ErrRecordNotFound
		}
		return ErrBookParams
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := checkDestination(tx, scope, row.UserId, row.CollectionId); err != nil {
			return err
		}
		if err := checkOwner(tx, scope, &model.AddressBook{}, "row_id", row.RowId); err != nil {
			return err
		}
		return requireRow(scope.apply(tx.Model(row)).Select("*").Omit("created_at", "Collection").Updates(row))
	})
}
func (s *AddressBookService) Delete(ctx context.Context, scope OwnerScope, id uint) error {
	db := s.db.WithContext(ctx)
	if err := checkOwner(db, scope, &model.AddressBook{}, "row_id", id); err != nil {
		return err
	}
	return requireRow(scope.apply(db.Where("row_id = ?", id)).Delete(&model.AddressBook{}))
}

func (s *TagService) Create(ctx context.Context, scope OwnerScope, tag *model.Tag) error {
	if !scope.managed {
		tag.UserId = scope.userID
	}
	if tag.UserId == 0 {
		return ErrBookParams
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := checkDestination(tx, scope, tag.UserId, tag.CollectionId); err != nil {
			return err
		}
		return tx.Create(tag).Error
	})
}
func (s *TagService) Update(ctx context.Context, scope OwnerScope, tag *model.Tag) error {
	if tag.Id == 0 {
		return ErrBookParams
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := checkDestination(tx, scope, tag.UserId, tag.CollectionId); err != nil {
			return err
		}
		if err := checkOwner(tx, scope, &model.Tag{}, "id", tag.Id); err != nil {
			return err
		}
		return requireRow(scope.apply(tx.Model(tag)).Select("*").Omit("created_at", "Collection").Updates(tag))
	})
}
func (s *TagService) Delete(ctx context.Context, scope OwnerScope, id uint) error {
	db := s.db.WithContext(ctx)
	if err := checkOwner(db, scope, &model.Tag{}, "id", id); err != nil {
		return err
	}
	return requireRow(scope.apply(db.Where("id = ?", id)).Delete(&model.Tag{}))
}
