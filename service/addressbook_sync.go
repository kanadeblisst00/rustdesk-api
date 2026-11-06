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
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ? AND collection_id = 0", userID).Order("row_id").Find(&peers).Error; err != nil {
			return err
		}
		return tx.Where("user_id = ? AND collection_id = 0", userID).Order("name").Find(&tags).Error
	})
	return
}

func (s *AddressBookService) SyncDefaultAddressBook(ctx context.Context, peers []*model.AddressBook, tags map[string]uint, userID uint) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
	for _, input := range peers {
		if input == nil || input.Id == "" || seen[input.Id] {
			return errors.New("invalid or duplicate address book device")
		}
		seen[input.Id] = true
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
			if peer.Platform == "" || peer.Username == "" || peer.Hostname == "" {
				var device model.Peer
				err := tx.Where("id = ?", peer.Id).First(&device).Error
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				if err == nil {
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
			}
			if err := tx.Create(peer).Error; err != nil {
				return err
			}
		} else {
			// Keep existing duplicate rows consistent without crossing collections.
			for _, current := range previous {
				if err := tx.Model(current).Select("username", "password", "hostname", "alias", "platform", "tags", "hash", "force_always_relay", "rdp_port", "rdp_username", "online", "login_name", "same_server").Updates(peer).Error; err != nil {
					return err
				}
			}
		}
	}
	for _, current := range stored {
		if !seen[current.Id] {
			if err := tx.Delete(current).Error; err != nil {
				return err
			}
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
