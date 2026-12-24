package service

import (
	"context"
	"errors"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/model/custom_types"
	"gorm.io/gorm"
)

// DefaultAddressBook returns a complete snapshot: pagination must not truncate a
// legacy full-replacement protocol, otherwise the next upload deletes entries.
func (s *AddressBookService) DefaultAddressBook(ctx context.Context, userID uint) (peers []*model.AddressBook, tags []*model.Tag, err error) {
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ? AND collection_id = 0", userID).Order("row_id").Find(&peers).Error; err != nil {
			return err
		}
		return tx.Where("user_id = ? AND collection_id = 0", userID).Order("name").Find(&tags).Error
	})
	return
}

func (s *AddressBookService) SyncDefaultAddressBook(ctx context.Context, peers []*model.AddressBook, tags map[string]uint, userID uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.updateDefaultAddressBook(tx, peers, userID); err != nil {
			return err
		}
		return updateDefaultTags(tx, userID, tags)
	})
}

func (s *AddressBookService) updateDefaultAddressBook(tx *gorm.DB, peers []*model.AddressBook, userID uint) error {
	var stored []*model.AddressBook
	if err := tx.Where("user_id = ? AND collection_id = 0", userID).Find(&stored).Error; err != nil {
		return err
	}
	byID := make(map[string][]*model.AddressBook, len(stored))
	for _, peer := range stored {
		byID[peer.Id] = append(byID[peer.Id], peer)
	}
	seen := make(map[string]bool, len(peers))
	var metadataIDs []string
	for _, input := range peers {
		if input == nil || input.Id == "" || seen[input.Id] {
			return errors.New("invalid or duplicate address book device")
		}
		seen[input.Id] = true
		if len(byID[input.Id]) == 0 && (input.Platform == "" || input.Username == "" || input.Hostname == "") {
			metadataIDs = append(metadataIDs, input.Id)
		}
	}
	// Bound IN clauses for SQLite's parameter limit and fetch only the fields
	// needed to enrich new entries. All reads remain on the transaction.
	const lookupBatchSize = 500
	metadata := make(map[string]model.Peer, len(metadataIDs))
	for start := 0; start < len(metadataIDs); start += lookupBatchSize {
		end := min(start+lookupBatchSize, len(metadataIDs))
		var devices []model.Peer
		if err := tx.Select("id", "os", "username", "hostname").Where("id IN ?", metadataIDs[start:end]).Find(&devices).Error; err != nil {
			return err
		}
		for _, device := range devices {
			metadata[device.Id] = device
		}
	}
	var additions []*model.AddressBook
	for _, input := range peers {
		// Copy only client-editable values; identity, ownership and associations
		// come from the authenticated scope, never from the submitted model.
		peer := &model.AddressBook{
			Id: input.Id, UserId: userID, Username: input.Username, Password: input.Password,
			Hostname: input.Hostname, Alias: input.Alias, Platform: input.Platform,
			Tags: input.Tags, Hash: input.Hash, ForceAlwaysRelay: input.ForceAlwaysRelay,
			RdpPort: input.RdpPort, RdpUsername: input.RdpUsername, Online: input.Online,
			LoginName: input.LoginName, SameServer: input.SameServer,
		}
		if peer.Tags == nil {
			peer.Tags = custom_types.AutoJson(`[]`)
		}
		previous := byID[peer.Id]
		if len(previous) == 0 {
			if device, ok := metadata[peer.Id]; ok {
				if peer.Platform == "" {
					peer.Platform = s.PlatformFromOs(device.Os)
				}
				if peer.Username == "" {
					peer.Username = device.Username
				}
				if peer.Hostname == "" {
					peer.Hostname = device.Hostname
				}
			}
			additions = append(additions, peer)
		} else {
			// Keep existing duplicate rows consistent without crossing collections.
			for _, current := range previous {
				if err := tx.Model(current).Select("username", "password", "hostname", "alias", "platform", "tags", "hash", "force_always_relay", "rdp_port", "rdp_username", "online", "login_name", "same_server").Updates(peer).Error; err != nil {
					return err
				}
			}
		}
	}
	// Each row has multiple bound columns; keep inserts below SQLite's older
	// 999-variable limit as well as PostgreSQL's larger limit.
	if len(additions) > 0 {
		if err := tx.CreateInBatches(additions, 25).Error; err != nil {
			return err
		}
	}
	var deletions []uint
	for _, current := range stored {
		if !seen[current.Id] {
			deletions = append(deletions, current.RowId)
		}
	}
	for start := 0; start < len(deletions); start += lookupBatchSize {
		end := min(start+lookupBatchSize, len(deletions))
		if err := tx.Where("user_id = ? AND collection_id = 0 AND row_id IN ?", userID, deletions[start:end]).Delete(&model.AddressBook{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func updateDefaultTags(tx *gorm.DB, userID uint, tags map[string]uint) error {
	var stored []*model.Tag
	if err := tx.Where("user_id = ? AND collection_id = 0", userID).Find(&stored).Error; err != nil {
		return err
	}
	seen := make(map[string]bool, len(stored))
	for _, tag := range stored {
		color, keep := tags[tag.Name]
		if !keep {
			if err := tx.Delete(tag).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Model(tag).Update("color", color).Error; err != nil {
				return err
			}
			seen[tag.Name] = true
		}
	}
	for name, color := range tags {
		if !seen[name] {
			if err := tx.Create(&model.Tag{Name: name, Color: color, UserId: userID}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
