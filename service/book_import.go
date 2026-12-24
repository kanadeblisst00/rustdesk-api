package service

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/model/custom_types"
	"gorm.io/gorm"
)

const bookLookupBatch = 500
const bookInsertBatch = 25

// A named collection and a default book have different lock rows. Acquire
// the lock before checking for existing devices, including the empty case.
func lockImportTarget(tx *gorm.DB, owner, cid uint) error {
	if owner == 0 {
		return ErrBookParams
	}
	if cid == 0 {
		result := tx.Model(&model.User{}).Where("id = ?", owner).UpdateColumn("id", gorm.Expr("id"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return nil
	}
	if err := lockCollections(tx, cid); err != nil {
		return err
	}
	var col model.AddressBookCollection
	if err := tx.First(&col, cid).Error; err != nil {
		return err
	}
	if col.UserId != owner {
		return ErrBookAccess
	}
	return nil
}

func (s *AddressBookService) ImportPeers(ctx context.Context, scope OwnerScope, owner, cid uint, ids []uint, tags []string) error {
	if !scope.managed {
		owner = scope.userID
	}
	if owner == 0 || !scope.allows(owner) {
		return ErrBookParams
	}
	if len(ids) == 0 {
		if scope.managed {
			return gorm.ErrRecordNotFound
		}
		return ErrBookParams
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	if len(slices.Compact(sorted)) != len(ids) {
		return gorm.ErrRecordNotFound
	}
	encoded, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockImportTarget(tx, owner, cid); err != nil {
			return err
		}
		for batch := range slices.Chunk(sorted, bookLookupBatch) {
			var peers []model.Peer
			q := scope.apply(tx.Model(&model.Peer{}))
			if err := q.Where("row_id IN ?", batch).Order("row_id").Find(&peers).Error; err != nil {
				return err
			}
			if len(peers) != len(batch) {
				return gorm.ErrRecordNotFound
			}
			deviceIDs := make([]string, 0, len(peers))
			for _, p := range peers {
				deviceIDs = append(deviceIDs, p.Id)
			}
			var stored []string
			if err := tx.Model(&model.AddressBook{}).Where("user_id = ? AND collection_id = ? AND id IN ?", owner, cid, deviceIDs).Pluck("id", &stored).Error; err != nil {
				return err
			}
			seen := make(map[string]bool, len(stored))
			for _, id := range stored {
				seen[id] = true
			}
			var additions []*model.AddressBook
			for i := range peers {
				if seen[peers[i].Id] {
					continue
				}
				row := s.FromPeer(&peers[i])
				row.UserId, row.CollectionId, row.Tags = owner, cid, encoded
				additions = append(additions, row)
				seen[row.Id] = true
			}
			if len(additions) > 0 {
				if err := tx.CreateInBatches(additions, bookInsertBatch).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// BatchCreate distributes a single device to selected owners. It is separate
// from importing selected peer rows into a single book.
func (s *AddressBookService) BatchCreate(ctx context.Context, rows []*model.AddressBook) error {
	targets := slices.Clone(rows)
	slices.SortStableFunc(targets, func(a, b *model.AddressBook) int {
		return cmp.Compare(a.UserId, b.UserId)
	})
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, row := range targets {
			if row.UserId == 0 {
				continue
			}
			if err := lockImportTarget(tx, row.UserId, row.CollectionId); err != nil {
				return err
			}
			var count int64
			if err := tx.Model(&model.AddressBook{}).Where("user_id = ? AND collection_id = ? AND id = ?", row.UserId, row.CollectionId, row.Id).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				if err := tx.Create(row).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Personal tag edits apply to the visible subset. Foreign IDs neither
// change foreign rows nor cancel changes to the user's matching rows.
func (s *AddressBookService) BatchUpdateTags(ctx context.Context, owner uint, ids []uint, tags []string) error {
	if owner == 0 || len(ids) == 0 {
		return gorm.ErrRecordNotFound
	}
	data, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		for batch := range slices.Chunk(ids, bookLookupBatch) {
			result := tx.Model(&model.AddressBook{}).Where("user_id = ? AND row_id IN ?", owner, batch).Update("tags", custom_types.AutoJson(data))
			if result.Error != nil {
				return result.Error
			}
			n += result.RowsAffected
		}
		if n == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}
