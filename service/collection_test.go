package service

import (
	"context"
	"errors"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func bookDB(t *testing.T) (*AddressBookService, *model.AddressBookCollection, []model.User) {
	t.Helper()
	db := testdb.Open(t)
	if err := db.AutoMigrate(&model.User{}, &model.Group{}, &model.AddressBookCollection{}, &model.AddressBookCollectionRule{}, &model.AddressBook{}, &model.Tag{}, &model.Peer{}); err != nil {
		t.Fatal(err)
	}
	users := []model.User{{Username: "owner", GroupId: 10}, {Username: "member", GroupId: 20}, {Username: "other", GroupId: 30}}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Group{IdModel: model.IdModel{Id: 20}, Name: "team"}).Error; err != nil {
		t.Fatal(err)
	}
	col := &model.AddressBookCollection{UserId: users[0].Id, Name: "shared"}
	if err := db.Create(col).Error; err != nil {
		t.Fatal(err)
	}
	return &AddressBookService{db}, col, users
}

func TestBookCollectionOwnership(t *testing.T) {
	s, col, users := bookDB(t)
	ctx := context.Background()
	mine, other := OwnedBy(users[0].Id), OwnedBy(users[1].Id)
	dest := &model.AddressBookCollection{Name: "theirs", UserId: users[0].Id}
	if err := s.CreateCollection(ctx, other, dest); err != nil || dest.UserId != users[1].Id {
		t.Fatalf("owner: %v", err)
	}
	if err := s.DeleteCollection(ctx, other, col.Id); !errors.Is(err, ErrBookAccess) {
		t.Fatal(err)
	}
	spoof := *col
	spoof.UserId = users[1].Id
	if err := s.UpdateCollection(ctx, mine, &spoof); err != nil || s.CollectionInfoById(col.Id).UserId != users[0].Id {
		t.Fatalf("owner changed: %v", err)
	}
	rule := model.AddressBookCollectionRule{UserId: users[0].Id, CollectionId: col.Id, Type: model.ShareAddressBookRuleTypePersonal, Rule: 1}
	for target, want := range map[uint]error{users[0].Id: ErrShareSelf, 999: gorm.ErrRecordNotFound} {
		rule.ToId = target
		if err := s.CreateRule(ctx, mine, &rule); !errors.Is(err, want) {
			t.Fatalf("target %d: %v", target, err)
		}
	}
	rule.ToId = users[1].Id
	if err := s.CreateRule(ctx, mine, &rule); err != nil {
		t.Fatal(err)
	}
	duplicate := rule
	duplicate.Id = 0
	if err := s.CreateRule(ctx, Managed(0), &duplicate); !errors.Is(err, ErrBookExists) {
		t.Fatal(err)
	}
	rule.Rule = 2
	if err := s.UpdateRule(ctx, other, &rule); !errors.Is(err, ErrBookAccess) {
		t.Fatal(err)
	}
	if err := s.UpdateRule(ctx, mine, &rule); err != nil {
		t.Fatal(err)
	}
	rule.CollectionId = dest.Id
	if err := s.UpdateRule(ctx, mine, &rule); !errors.Is(err, ErrBookParams) {
		t.Fatal(err)
	}
	if err := s.DeleteRule(ctx, other, rule.Id); !errors.Is(err, ErrBookAccess) {
		t.Fatal(err)
	}
	if err := s.DeleteRule(ctx, mine, rule.Id); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCollection(ctx, Managed(0), col.Id); err != nil {
		t.Fatal(err)
	}
}

func TestBookAdminAndPersonalWrites(t *testing.T) {
	s, col, users := bookDB(t)
	tags := &TagService{db: s.db}
	ctx := context.Background()
	mine, other := OwnedBy(users[0].Id), OwnedBy(users[1].Id)
	row := syncBook("device", users[1].Id, col.Id)
	tag := &model.Tag{Name: "label", UserId: users[1].Id, CollectionId: col.Id}
	if err := s.Create(ctx, mine, row); err != nil {
		t.Fatal(err)
	}
	if err := tags.Create(ctx, mine, tag); err != nil {
		t.Fatal(err)
	}
	if tag.UserId != users[0].Id || row.UserId != users[0].Id {
		t.Fatal("spoofed owner accepted")
	}
	if err := s.Create(ctx, mine, row); !errors.Is(err, ErrBookExists) {
		t.Fatal(err)
	}
	if err := s.Create(ctx, other, syncBook("foreign", 0, col.Id)); !errors.Is(err, ErrBookParams) {
		t.Fatal(err)
	}
	if err := tags.Create(ctx, other, &model.Tag{Name: "foreign", CollectionId: col.Id}); !errors.Is(err, ErrBookParams) {
		t.Fatal(err)
	}
	row.CollectionId, tag.CollectionId = 0, 0
	row.UserId, tag.UserId = users[1].Id, users[1].Id
	for _, err := range []error{s.Update(ctx, other, row), tags.Update(ctx, other, tag), s.Delete(ctx, other, row.RowId), tags.Delete(ctx, other, tag.Id)} {
		if !errors.Is(err, ErrBookAccess) {
			t.Fatalf("foreign change: %v", err)
		}
	}
	row.UserId, tag.UserId = users[0].Id, users[0].Id
	row.Username = ""
	if err := s.Update(ctx, mine, row); err != nil {
		t.Fatal(err)
	}
	if err := tags.Update(ctx, mine, tag); err != nil {
		t.Fatal(err)
	}
	if got := s.InfoByUserIdAndIdAndCid(users[0].Id, row.Id, 0); got.RowId == 0 || got.Username != "" {
		t.Fatal("clear or move lost")
	}
	if err := s.Delete(ctx, Managed(0), row.RowId); err != nil {
		t.Fatal(err)
	}
	if err := tags.Delete(ctx, Managed(0), tag.Id); err != nil {
		t.Fatal(err)
	}
}
