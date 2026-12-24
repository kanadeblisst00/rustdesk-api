package service

import (
	"context"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

// WithFilter applies the optional admin user filter without overriding a personal route.
func (scope OwnerScope) WithFilter(id int) OwnerScope {
	if scope.managed && scope.userID == 0 && id > 0 {
		scope.userID = uint(id)
	}
	return scope
}

type PeerFilter struct {
	ID, Hostname, UUIDs, Username, IP, Alias string
	TimeAgo                                  int
	RowIDs                                   []uint
}

func (s *PeerService) List(ctx context.Context, scope OwnerScope, page, size uint, f PeerFilter) (*model.PeerList, error) {
	q := scope.apply(s.db.WithContext(ctx).Model(&model.Peer{}))
	if f.RowIDs != nil {
		q = q.Where("row_id IN ?", f.RowIDs)
	}
	if f.TimeAgo > 0 {
		q = q.Where("last_online_time < ?", time.Now().Unix()-int64(f.TimeAgo))
	}
	if f.TimeAgo < 0 {
		q = q.Where("last_online_time > ?", time.Now().Unix()+int64(f.TimeAgo))
	}
	if f.ID != "" {
		q = q.Where("id LIKE ?", "%"+f.ID+"%")
	}
	if f.Hostname != "" {
		q = q.Where("hostname LIKE ?", "%"+f.Hostname+"%")
	}
	if f.UUIDs != "" {
		q = q.Where("uuid IN (?)", f.UUIDs)
	}
	if scope.managed {
		if f.Username != "" {
			q = q.Where("username LIKE ?", "%"+f.Username+"%")
		}
		if f.IP != "" {
			q = q.Where("last_online_ip LIKE ?", "%"+f.IP+"%")
		}
		if f.Alias != "" {
			q = q.Where("alias LIKE ?", "%"+f.Alias+"%")
		}
	}
	return peerPage(q, page, size)
}
func (s *PeerService) SimpleData(ctx context.Context, ids []string) (*model.PeerList, error) {
	return peerPage(s.db.WithContext(ctx).Model(&model.Peer{}).Select("id,version").Where("id IN ?", ids), 1, MaxPageSize)
}
func (s *PeerService) ListByUserIds(ctx context.Context, userIDs []uint, page, size uint) (*model.PeerList, error) {
	return peerPage(s.db.WithContext(ctx).Model(&model.Peer{}).Where("user_id IN ?", userIDs), page, size)
}
func peerPage(q *gorm.DB, page, size uint) (*model.PeerList, error) {
	res := &model.PeerList{}
	var err error
	res.Pagination, err = readPage(q, page, size, &res.Peers)
	return res, err
}

type AddressFilter struct {
	ID, Username, Hostname string
	CollectionID           *int
	RowIDs                 []uint
}

func collectionFilter(q *gorm.DB, id *int) *gorm.DB {
	// nil and negative IDs mean all collections. Zero selects the default collection.
	if id != nil && *id >= 0 {
		q = q.Where("collection_id = ?", *id)
	}
	return q.Preload("Collection", func(tx *gorm.DB) *gorm.DB { return tx.Select("id", "name") })
}
func (s *AddressBookService) List(ctx context.Context, scope OwnerScope, page, size uint, f AddressFilter) (*model.AddressBookList, error) {
	q := scope.apply(s.db.WithContext(ctx).Model(&model.AddressBook{}))
	if f.RowIDs != nil {
		q = q.Where("row_id IN ?", f.RowIDs)
	}
	if f.ID != "" {
		q = q.Where("id LIKE ?", "%"+f.ID+"%")
	}
	if f.Username != "" {
		q = q.Where("username LIKE ?", "%"+f.Username+"%")
	}
	if f.Hostname != "" {
		q = q.Where("hostname LIKE ?", "%"+f.Hostname+"%")
	}
	q = collectionFilter(q, f.CollectionID)
	res := &model.AddressBookList{}
	var err error
	res.Pagination, err = readPage(q, page, size, &res.AddressBooks)
	return res, err
}

func (s *TagService) List(ctx context.Context, scope OwnerScope, page, size uint, collectionID *int) (*model.TagList, error) {
	q := scope.apply(s.db.WithContext(ctx).Model(&model.Tag{}))
	res := &model.TagList{}
	var err error
	res.Pagination, err = readPage(collectionFilter(q, collectionID), page, size, &res.Tags)
	return res, err
}

func (s *AddressBookService) ListCollection(ctx context.Context, scope OwnerScope, page, size uint) (*model.AddressBookCollectionList, error) {
	q := scope.apply(s.db.WithContext(ctx).Model(&model.AddressBookCollection{}))
	res := &model.AddressBookCollectionList{}
	var err error
	res.Pagination, err = readPage(q, page, size, &res.AddressBookCollection)
	return res, err
}
func (s *AddressBookService) ListRules(ctx context.Context, scope OwnerScope, page, size uint, collectionID int) (*model.AddressBookCollectionRuleList, error) {
	q := scope.apply(s.db.WithContext(ctx).Model(&model.AddressBookCollectionRule{}))
	if collectionID > 0 {
		q = q.Where("collection_id = ?", collectionID)
	}
	res := &model.AddressBookCollectionRuleList{}
	var err error
	res.Pagination, err = readPage(q, page, size, &res.AddressBookCollectionRule)
	return res, err
}

// Client views have different projections and limits from the admin lists.
func (s *AddressBookService) ClientPeers(ctx context.Context, userID, cid, size uint) (*model.AddressBookList, error) {
	res := &model.AddressBookList{}
	var err error
	q := s.db.WithContext(ctx).Model(&model.AddressBook{}).Where("user_id = ? AND collection_id = ?", userID, cid)
	res.Pagination, err = readPage(q, 1, size, &res.AddressBooks)
	return res, err
}
func (s *TagService) ClientTags(ctx context.Context, userID, cid uint) ([]*model.Tag, error) {
	var tags []*model.Tag
	err := s.db.WithContext(ctx).Where("user_id = ? AND collection_id = ?", userID, cid).Order("name,id").Limit(int(MaxPageSize)).Find(&tags).Error
	return tags, err
}
