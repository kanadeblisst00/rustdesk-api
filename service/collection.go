package service

import (
	"context"
	"errors"
	"slices"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

// BookError is a public translation key. SQL errors never pass through as keys.
type BookError string

func (e BookError) Error() string { return string(e) }

const (
	ErrBookParams BookError = "ParamsError"
	ErrBookAccess BookError = "NoAccess"
	ErrBookExists BookError = "ItemExists"
	ErrShareSelf  BookError = "CannotShareToSelf"
)

func BookErrorKey(err error) string {
	var key BookError
	if errors.As(err, &key) {
		return string(key)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "ItemNotFound"
	}
	return "OperationFailed"
}

// PostgreSQL takes a row lock. SQLite takes its write lock before the first
// lookup. Moving a rule locks both collections in ascending order.
func lockCollections(tx *gorm.DB, ids ...uint) error {
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		if id == 0 {
			continue
		}
		if err := tx.Model(&model.AddressBookCollection{}).Where("id = ?", id).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
			return err
		}
	}
	return nil
}

func (scope OwnerScope) allows(owner uint) bool {
	return scope.managed && scope.userID == 0 || owner != 0 && owner == scope.userID
}
func (s *AddressBookService) CreateCollection(ctx context.Context, scope OwnerScope, c *model.AddressBookCollection) error {
	if !scope.managed {
		c.UserId = scope.userID
	}
	if c.UserId == 0 || !scope.allows(c.UserId) {
		return ErrBookParams
	}
	return s.db.WithContext(ctx).Create(c).Error
}
func (s *AddressBookService) changeCollection(ctx context.Context, scope OwnerScope, id uint, fn func(*gorm.DB, *model.AddressBookCollection) error) error {
	if id == 0 {
		return ErrBookParams
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCollections(tx, id); err != nil {
			return err
		}
		var old model.AddressBookCollection
		if err := tx.First(&old, id).Error; err != nil {
			return err
		}
		if !scope.allows(old.UserId) {
			return ErrBookAccess
		}
		return fn(tx, &old)
	})
}
func (s *AddressBookService) UpdateCollection(ctx context.Context, scope OwnerScope, c *model.AddressBookCollection) error {
	return s.changeCollection(ctx, scope, c.Id, func(tx *gorm.DB, old *model.AddressBookCollection) error {
		if !scope.managed {
			c.UserId = old.UserId
		}
		return tx.Model(old).Updates(c).Error
	})
}
func (s *AddressBookService) DeleteCollection(ctx context.Context, scope OwnerScope, id uint) error {
	return s.changeCollection(ctx, scope, id, func(tx *gorm.DB, old *model.AddressBookCollection) error {
		for _, rows := range []any{&model.AddressBookCollectionRule{}, &model.AddressBook{}, &model.Tag{}} {
			if err := tx.Where("collection_id = ?", id).Delete(rows).Error; err != nil {
				return err
			}
		}
		return tx.Delete(old).Error
	})
}

func checkRule(tx *gorm.DB, t *model.AddressBookCollectionRule, except uint) error {
	if t.CollectionId == 0 || t.UserId == 0 || t.ToId == 0 || t.Rule < model.ShareAddressBookRuleRuleRead || t.Rule > model.ShareAddressBookRuleRuleFullControl {
		return ErrBookParams
	}
	var count int64
	if err := tx.Model(&model.AddressBookCollection{}).Where("id = ? AND user_id = ?", t.CollectionId, t.UserId).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return ErrBookParams
	}
	var target any
	switch t.Type {
	case model.ShareAddressBookRuleTypePersonal:
		if t.ToId == t.UserId {
			return ErrShareSelf
		}
		target = &model.User{}
	case model.ShareAddressBookRuleTypeGroup:
		target = &model.Group{}
	default:
		return ErrBookParams
	}
	if err := tx.Select("id").First(target, t.ToId).Error; err != nil {
		return err
	}
	q := tx.Model(&model.AddressBookCollectionRule{}).Where("type = ? AND to_id = ? AND collection_id = ?", t.Type, t.ToId, t.CollectionId)
	if except != 0 {
		q = q.Where("id <> ?", except)
	}
	if err := q.Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return ErrBookExists
	}
	return nil
}
func (s *AddressBookService) CreateRule(ctx context.Context, scope OwnerScope, t *model.AddressBookCollectionRule) error {
	if !scope.managed {
		t.UserId = scope.userID
	}
	if !scope.allows(t.UserId) {
		return ErrBookAccess
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCollections(tx, t.CollectionId); err != nil {
			return err
		}
		if err := checkRule(tx, t, 0); err != nil {
			return err
		}
		return tx.Create(t).Error
	})
}

// Recheck the original owner and collection after locking. A concurrent move
// must not turn an authorized edit into a write against another collection.
func (s *AddressBookService) changeRule(ctx context.Context, scope OwnerScope, id uint, next *model.AddressBookCollectionRule) error {
	if id == 0 {
		return ErrBookParams
	}
	db := s.db.WithContext(ctx)
	var old model.AddressBookCollectionRule
	if err := db.First(&old, id).Error; err != nil {
		return err
	}
	if !scope.allows(old.UserId) {
		return ErrBookAccess
	}
	var target uint
	if next != nil {
		if !scope.allows(next.UserId) {
			return ErrBookAccess
		}
		target = next.CollectionId
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lockCollections(tx, old.CollectionId, target); err != nil {
			return err
		}
		q := tx.Where("id = ? AND user_id = ? AND collection_id = ?", id, old.UserId, old.CollectionId)
		var result *gorm.DB
		if next == nil {
			result = q.Delete(&model.AddressBookCollectionRule{})
		} else {
			if err := checkRule(tx, next, id); err != nil {
				return err
			}
			result = q.Model(&model.AddressBookCollectionRule{}).Updates(next)
		}
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}
func (s *AddressBookService) UpdateRule(ctx context.Context, scope OwnerScope, t *model.AddressBookCollectionRule) error {
	return s.changeRule(ctx, scope, t.Id, t)
}
func (s *AddressBookService) DeleteRule(ctx context.Context, scope OwnerScope, id uint) error {
	return s.changeRule(ctx, scope, id, nil)
}
