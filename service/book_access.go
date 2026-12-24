package service

import (
	"context"
	"errors"
	"slices"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

type BookRef struct{ GroupID, OwnerID, CollectionID uint }
type BookProfile struct {
	BookRef
	Name, Owner string
	Rule        int
}

func (ref BookRef) rows(tx *gorm.DB) *gorm.DB {
	return tx.Where("user_id = ? AND collection_id = ?", ref.OwnerID, ref.CollectionID)
}

// Both the directory and individual actions use the first rule per target,
// matching the original single-action query even if historical duplicates exist.
func bookRules(db *gorm.DB, actor *model.User, collection uint) (map[uint][]model.AddressBookCollectionRule, error) {
	q := db.Where("((type = ? AND to_id = ?) OR (type = ? AND to_id = ?))", model.ShareAddressBookRuleTypePersonal, actor.Id, model.ShareAddressBookRuleTypeGroup, actor.GroupId)
	if collection != 0 {
		q = q.Where("collection_id = ?", collection)
	}
	var rules []model.AddressBookCollectionRule
	if err := q.Order("id").Find(&rules).Error; err != nil {
		return nil, err
	}
	result := make(map[uint][]model.AddressBookCollectionRule)
	for _, r := range rules {
		result[r.CollectionId] = append(result[r.CollectionId], r)
	}
	return result, nil
}
func bookLevel(actor *model.User, owner uint, rules []model.AddressBookCollectionRule) int {
	if actor.Id == owner {
		return model.ShareAddressBookRuleRuleFullControl
	}
	seen := map[int]bool{}
	level := 0
	for _, rule := range rules {
		if seen[rule.Type] {
			continue
		}
		seen[rule.Type] = true
		if rule.UserId == owner {
			level = max(level, rule.Rule)
		}
	}
	return level
}
func (s *AddressBookService) Profiles(ctx context.Context, actor *model.User) ([]BookProfile, error) {
	own, err := s.ListCollection(ctx, OwnedBy(actor.Id), 1, 100)
	if err != nil {
		return nil, err
	}
	var profiles []BookProfile
	for _, c := range own.AddressBookCollection {
		profiles = append(profiles, BookProfile{BookRef{actor.GroupId, actor.Id, c.Id}, c.Name, actor.Username, model.ShareAddressBookRuleRuleFullControl})
	}
	db := s.db.WithContext(ctx)
	rules, err := bookRules(db, actor, 0)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(rules))
	for id := range rules {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for batch := range slices.Chunk(ids, 500) {
		var collections []model.AddressBookCollection
		if err := db.Where("id IN ?", batch).Order("id").Find(&collections).Error; err != nil {
			return nil, err
		}
		var ownerIDs []uint
		for _, c := range collections {
			ownerIDs = append(ownerIDs, c.UserId)
		}
		var users []model.User
		if err := db.Select("id", "group_id", "username").Where("id IN ?", ownerIDs).Find(&users).Error; err != nil {
			return nil, err
		}
		owners := make(map[uint]model.User, len(users))
		for _, u := range users {
			owners[u.Id] = u
		}
		for _, c := range collections {
			u, ok := owners[c.UserId]
			if !ok || u.Id == actor.Id {
				continue
			}
			level := bookLevel(actor, c.UserId, rules[c.Id])
			if level >= model.ShareAddressBookRuleRuleRead {
				profiles = append(profiles, BookProfile{BookRef{u.GroupId, u.Id, c.Id}, c.Name, u.Username, level})
			}
		}
	}
	return profiles, nil
}

func authorizeBook(tx *gorm.DB, actor *model.User, ref BookRef, need int) error {
	if actor == nil || actor.Id == 0 || ref.GroupID == 0 || ref.OwnerID == 0 {
		return ErrBookParams
	}
	owner := actor
	if actor.Id != ref.OwnerID {
		if ref.CollectionID == 0 {
			return ErrBookParams
		}
		owner = &model.User{}
		if err := tx.Select("id", "group_id").First(owner, ref.OwnerID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBookParams
			}
			return err
		}
	}
	if owner.GroupId != ref.GroupID {
		return ErrBookParams
	}
	if ref.CollectionID == 0 {
		return nil
	}
	var count int64
	if err := tx.Model(&model.AddressBookCollection{}).Where("id = ? AND user_id = ?", ref.CollectionID, ref.OwnerID).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return ErrBookParams
	}
	if actor.Id == ref.OwnerID {
		return nil
	}
	rules, err := bookRules(tx, actor, ref.CollectionID)
	if err != nil {
		return err
	}
	if bookLevel(actor, ref.OwnerID, rules[ref.CollectionID]) < need {
		return ErrBookAccess
	}
	return nil
}
func (s *AddressBookService) BookPeers(ctx context.Context, actor *model.User, ref BookRef) (*model.AddressBookList, error) {
	if err := authorizeBook(s.db.WithContext(ctx), actor, ref, model.ShareAddressBookRuleRuleRead); err != nil {
		return nil, err
	}
	return s.ClientPeers(ctx, ref.OwnerID, ref.CollectionID, MaxPageSize)
}
func (s *AddressBookService) BookTags(ctx context.Context, actor *model.User, ref BookRef) ([]*model.Tag, error) {
	if err := authorizeBook(s.db.WithContext(ctx), actor, ref, model.ShareAddressBookRuleRuleRead); err != nil {
		return nil, err
	}
	return (&TagService{db: s.db}).ClientTags(ctx, ref.OwnerID, ref.CollectionID)
}
func (s *AddressBookService) changeBook(ctx context.Context, actor *model.User, ref BookRef, need int, change func(*gorm.DB) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCollections(tx, ref.CollectionID); err != nil {
			return err
		}
		if err := authorizeBook(tx, actor, ref, need); err != nil {
			return err
		}
		return change(tx)
	})
}
