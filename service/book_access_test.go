package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func TestBookPermissions(t *testing.T) {
	s, col, users := bookDB(t)
	actor := &users[1]
	ctx := context.Background()
	ref := BookRef{users[0].GroupId, users[0].Id, col.Id}
	personal := &model.AddressBookCollectionRule{UserId: ref.OwnerID, CollectionId: col.Id, Rule: 1, Type: 1, ToId: actor.Id}
	group := &model.AddressBookCollectionRule{UserId: ref.OwnerID, CollectionId: col.Id, Rule: 2, Type: 2, ToId: actor.GroupId}
	if err := s.CreateRule(ctx, Managed(0), personal); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRule(ctx, Managed(0), group); err != nil {
		t.Fatal(err)
	}
	duplicate := *personal
	duplicate.Id, duplicate.Rule = 0, 3
	if err := s.db.Create(&duplicate).Error; err != nil {
		t.Fatal(err)
	}
	profiles, err := s.Profiles(ctx, actor)
	if err != nil || len(profiles) != 1 || profiles[0].Rule != 2 || profiles[0].BookRef != ref {
		t.Fatalf("directory: %+v %v", profiles, err)
	}
	for _, bad := range []BookRef{{}, {10, ref.OwnerID, 0}, {11, ref.OwnerID, col.Id}, {10, ref.OwnerID, col.Id + 10}, {20, actor.Id, col.Id}} {
		if _, err := s.BookPeers(ctx, actor, bad); !errors.Is(err, ErrBookParams) {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	if _, err := s.BookTags(ctx, &users[2], ref); !errors.Is(err, ErrBookAccess) {
		t.Fatal(err)
	}
	if err := s.AddBookPeer(ctx, actor, ref, syncBook("same", 99, 99)); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(syncBook("same", ref.OwnerID, 0)).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.AddBookTag(ctx, actor, ref, &model.Tag{Name: "old", Color: 88}); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameBookTag(ctx, actor, ref, "old", "new"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateBookTag(ctx, actor, ref, "new", 0); err != nil {
		t.Fatal(err)
	}
	tags, err := s.BookTags(ctx, actor, ref)
	if err != nil || len(tags) != 1 || tags[0].Color != 0 || tags[0].Name != "new" {
		t.Fatalf("tags: %+v %v", tags, err)
	}
	if err := s.DeleteBookPeers(ctx, actor, ref, []string{"same"}); !errors.Is(err, ErrBookAccess) {
		t.Fatal(err)
	}
	if err := s.DeleteBookTags(ctx, actor, ref, []string{"new"}); !errors.Is(err, ErrBookAccess) {
		t.Fatal(err)
	}
	if err := s.DeleteRule(ctx, Managed(0), group.Id); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateBookPeer(ctx, actor, ref, PeerPatch{ID: "same"}); !errors.Is(err, ErrBookAccess) {
		t.Fatal(err)
	}
	if _, err := s.BookPeers(ctx, actor, ref); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBookPeers(ctx, &users[0], ref, []string{"same", "missing"}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
	if err := s.DeleteBookTags(ctx, &users[0], ref, []string{"new", "missing"}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
	if err := s.DeleteBookTags(ctx, &users[0], ref, []string{"new"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBookPeers(ctx, &users[0], ref, []string{"same"}); err != nil {
		t.Fatal(err)
	}
	if s.InfoByUserIdAndIdAndCid(ref.OwnerID, "same", 0).RowId == 0 {
		t.Fatal("deleted from the default book")
	}
}

func TestBookRevocationSerializesWrites(t *testing.T) {
	s, col, users := bookDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ref := BookRef{users[0].GroupId, users[0].Id, col.Id}
	grant := &model.AddressBookCollectionRule{UserId: ref.OwnerID, CollectionId: col.Id, Rule: 3, Type: 1, ToId: users[1].Id}
	if err := s.CreateRule(ctx, Managed(0), grant); err != nil {
		t.Fatal(err)
	}
	// Hold the revocation transaction open while a writer attempts to acquire
	// the same collection. The writer must check the grant after it commits.
	tx := s.db.WithContext(ctx).Begin()
	defer tx.Rollback()
	if err := (&AddressBookService{db: tx}).DeleteRule(ctx, Managed(0), grant.Id); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(started)
		result <- s.AddBookTag(ctx, &users[1], ref, &model.Tag{Name: "revoked"})
	}()
	<-started
	select {
	case err := <-result:
		t.Fatalf("writer did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, ErrBookAccess) {
		t.Fatalf("stale grant: %v", err)
	}
	tags, err := s.BookTags(ctx, &users[0], ref)
	if err != nil || len(tags) != 0 {
		t.Fatalf("revoked write persisted: %v %v", tags, err)
	}
}
