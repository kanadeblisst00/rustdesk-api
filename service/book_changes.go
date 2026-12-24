package service

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/model/custom_types"
	"gorm.io/gorm"
)

func (s *AddressBookService) AddBookPeer(ctx context.Context, actor *model.User, ref BookRef, peer *model.AddressBook) error {
	return s.changeBook(ctx, actor, ref, model.ShareAddressBookRuleRuleReadWrite, func(tx *gorm.DB) error {
		peer.UserId, peer.CollectionId = ref.OwnerID, ref.CollectionID
		peer.Collection = nil
		if peer.Platform == "" || peer.Username == "" || peer.Hostname == "" {
			var device model.Peer
			err := tx.Where("id = ?", peer.Id).First(&device).Error
			if err == nil {
				peer.Platform = s.PlatformFromOs(device.Os)
				peer.Username, peer.Hostname = device.Username, device.Hostname
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		return tx.Create(peer).Error
	})
}

type PeerPatch struct {
	ID                    string
	Alias, Password, Hash *string
	Tags                  json.RawMessage
}

func (s *AddressBookService) UpdateBookPeer(ctx context.Context, actor *model.User, ref BookRef, patch PeerPatch) error {
	if patch.ID == "" {
		return ErrBookParams
	}
	return s.changeBook(ctx, actor, ref, model.ShareAddressBookRuleRuleReadWrite, func(tx *gorm.DB) error {
		var peer model.AddressBook
		if err := ref.rows(tx).Where("id = ?", patch.ID).First(&peer).Error; err != nil {
			return err
		}
		values := map[string]any{}
		if patch.Alias != nil {
			values["alias"] = *patch.Alias
		}
		if patch.Password != nil {
			values["password"] = *patch.Password
		}
		if patch.Hash != nil {
			values["hash"] = *patch.Hash
		}
		if patch.Tags != nil {
			values["tags"] = custom_types.AutoJson(patch.Tags)
		}
		return ref.rows(tx).Model(&peer).Updates(values).Error
	})
}

func (s *AddressBookService) DeleteBookPeers(ctx context.Context, actor *model.User, ref BookRef, ids []string) error {
	return s.changeBook(ctx, actor, ref, model.ShareAddressBookRuleRuleFullControl, func(tx *gorm.DB) error {
		for _, id := range ids {
			var peer model.AddressBook
			if err := ref.rows(tx).Where("id = ?", id).First(&peer).Error; err != nil {
				return err
			}
			if err := ref.rows(tx).Delete(&peer).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (ref BookRef) tag(tx *gorm.DB, name string) (*model.Tag, error) {
	var tag model.Tag
	err := ref.rows(tx).Where("name = ?", name).First(&tag).Error
	return &tag, err
}
func (ref BookRef) checkNewName(tx *gorm.DB, name string) error {
	_, err := ref.tag(tx, name)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err == nil {
		return ErrBookExists
	}
	return err
}
func (s *AddressBookService) AddBookTag(ctx context.Context, actor *model.User, ref BookRef, tag *model.Tag) error {
	return s.changeBook(ctx, actor, ref, model.ShareAddressBookRuleRuleReadWrite, func(tx *gorm.DB) error {
		if err := ref.checkNewName(tx, tag.Name); err != nil {
			return err
		}
		tag.UserId, tag.CollectionId, tag.Collection = ref.OwnerID, ref.CollectionID, nil
		return tx.Create(tag).Error
	})
}
func (s *AddressBookService) RenameBookTag(ctx context.Context, actor *model.User, ref BookRef, old, name string) error {
	return s.changeBook(ctx, actor, ref, model.ShareAddressBookRuleRuleReadWrite, func(tx *gorm.DB) error {
		tag, err := ref.tag(tx, old)
		if err != nil {
			return err
		}
		if err := ref.checkNewName(tx, name); err != nil {
			return err
		}
		return ref.rows(tx).Model(tag).Update("name", name).Error
	})
}
func (s *AddressBookService) UpdateBookTag(ctx context.Context, actor *model.User, ref BookRef, name string, color uint) error {
	return s.changeBook(ctx, actor, ref, model.ShareAddressBookRuleRuleReadWrite, func(tx *gorm.DB) error {
		tag, err := ref.tag(tx, name)
		if err != nil {
			return err
		}
		return ref.rows(tx).Model(tag).Update("color", color).Error
	})
}
func (s *AddressBookService) DeleteBookTags(ctx context.Context, actor *model.User, ref BookRef, names []string) error {
	return s.changeBook(ctx, actor, ref, model.ShareAddressBookRuleRuleFullControl, func(tx *gorm.DB) error {
		for _, name := range names {
			tag, err := ref.tag(tx, name)
			if err != nil {
				return err
			}
			if err := ref.rows(tx).Delete(tag).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
