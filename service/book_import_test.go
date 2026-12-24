package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func TestBookImportBoundaries(t *testing.T) {
	ctx := context.Background()
	s, col, users := bookDB(t)
	owner, other := users[0].Id, users[1].Id
	peers := make([]model.Peer, 1002)
	for i := range peers {
		peers[i] = model.Peer{UserId: owner, Id: fmt.Sprintf("dev%04d", i), Username: "device-user", Hostname: "host", Os: "windows"}
	}
	peers[1001].UserId = other
	if err := s.db.CreateInBatches(&peers, 25).Error; err != nil {
		t.Fatal(err)
	}
	var ids []uint
	for _, peer := range peers {
		ids = append(ids, peer.RowId)
	}
	for _, test := range []struct {
		scope     OwnerScope
		target    uint
		selection []uint
		want      error
	}{
		{OwnedBy(owner), other, nil, ErrBookParams},
		{OwnedBy(owner), owner, ids, gorm.ErrRecordNotFound},
		{OwnedBy(owner), owner, []uint{ids[0], 700000}, gorm.ErrRecordNotFound},
		{Managed(0), owner, []uint{ids[0], ids[0]}, gorm.ErrRecordNotFound},
		{Managed(0), other, ids[:1], ErrBookAccess},
	} {
		if err := s.ImportPeers(ctx, test.scope, test.target, col.Id, test.selection, nil); !errors.Is(err, test.want) {
			t.Fatalf("selection: %v", err)
		}
	}
	count := func(want int64) {
		t.Helper()
		var n int64
		if err := s.db.Model(&model.AddressBook{}).Where("collection_id = ?", col.Id).Count(&n).Error; err != nil || n != want {
			t.Fatalf("stored %d, want %d: %v", n, want, err)
		}
	}
	count(0)
	for _, n := range []int{999, 1000, 1001, 1001} {
		if err := s.ImportPeers(ctx, OwnedBy(owner), other, col.Id, ids[:n], []string{"keep"}); err != nil {
			t.Fatal(err)
		}
		count(int64(n))
	}
	if err := s.ImportPeers(ctx, Managed(0), owner, 0, ids[1001:], nil); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportPeers(ctx, Managed(0), other, 0, ids[1001:], []string{"foreign"}); err != nil {
		t.Fatal(err)
	}
	foreign := s.InfoByUserIdAndIdAndCid(other, peers[1001].Id, 0)
	if foreign.RowId == 0 || foreign.Platform != "Windows" || foreign.Hostname != "host" {
		t.Fatal("missing metadata")
	}
	var rowIDs []uint
	if err := s.db.Model(&model.AddressBook{}).Where("user_id = ? AND collection_id = ?", owner, col.Id).Order("row_id").Pluck("row_id", &rowIDs).Error; err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{999, 1000, 1001} {
		selection := append([]uint{foreign.RowId}, rowIDs[:n]...)
		if err := s.BatchUpdateTags(ctx, owner, selection, []string{fmt.Sprint(n)}); err != nil {
			t.Fatal(err)
		}
		var stored []model.AddressBook
		if err := s.db.Where("collection_id = ?", col.Id).Order("row_id").Find(&stored).Error; err != nil {
			t.Fatal(err)
		}
		for i, row := range stored {
			expected := "[\"keep\"]"
			if i < n {
				expected = fmt.Sprintf("[\"%d\"]", n)
			}
			if string(row.Tags) != expected {
				t.Fatalf("row %d = %s want %s", i, row.Tags, expected)
			}
		}
	}
	if got := s.InfoByUserIdAndIdAndCid(other, peers[1001].Id, 0); string(got.Tags) != "[\"foreign\"]" {
		t.Fatal("foreign tags changed")
	}
	if err := s.BatchUpdateTags(ctx, owner, []uint{foreign.RowId}, nil); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
}

func TestBookImportRollbackAndConcurrency(t *testing.T) {
	s, col, users := bookDB(t)
	owner := users[0].Id
	ctx := context.Background()
	peers := make([]model.Peer, 501)
	for i := range peers {
		peers[i] = model.Peer{UserId: owner, Id: fmt.Sprintf("r%d", i)}
	}
	if err := s.db.CreateInBatches(&peers, 25).Error; err != nil {
		t.Fatal(err)
	}
	var ids []uint
	for _, peer := range peers {
		ids = append(ids, peer.RowId)
	}
	run := func() error { return s.ImportPeers(ctx, OwnedBy(owner), owner, col.Id, ids, []string{"initial"}) }
	injected := errors.New("last batch")
	calls := 0
	if err := s.db.Callback().Create().Before("gorm:create").Register("fail_last", func(tx *gorm.DB) {
		if tx.Statement.Table == "address_books" {
			calls++
			if calls == 21 {
				tx.AddError(injected)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := run(); !errors.Is(err, injected) {
		t.Fatalf("last insert: %v", err)
	}
	if err := s.db.Callback().Create().Remove("fail_last"); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := s.db.Model(&model.AddressBook{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("partial import: %d %v", n, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := run(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var rows []uint
	if err := s.db.Model(&model.AddressBook{}).Pluck("row_id", &rows).Error; err != nil || len(rows) != 501 {
		t.Fatalf("concurrent import: %d %v", len(rows), err)
	}
	calls = 0
	if err := s.db.Callback().Update().Before("gorm:update").Register("tag_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "address_books" {
			calls++
			if calls == 2 {
				tx.AddError(injected)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.BatchUpdateTags(ctx, owner, rows, []string{}); !errors.Is(err, injected) {
		t.Fatalf("last tag edit: %v", err)
	}
	var stored []model.AddressBook
	if err := s.db.Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range stored {
		if string(row.Tags) != "[\"initial\"]" {
			t.Fatal("partial tag update")
		}
	}
}

func TestBookBatchCreate(t *testing.T) {
	s, col, users := bookDB(t)
	ctx := context.Background()
	batch := []*model.AddressBook{syncBook("multi", users[0].Id, 0), syncBook("multi", users[1].Id, 0)}
	for i := 0; i < 2; i++ {
		if err := s.BatchCreate(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	var n int64
	if err := s.db.Model(&model.AddressBook{}).Count(&n).Error; err != nil || n != 2 {
		t.Fatalf("multi-user count %d: %v", n, err)
	}
	if err := s.BatchCreate(ctx, []*model.AddressBook{syncBook("bad", users[1].Id, col.Id)}); !errors.Is(err, ErrBookAccess) {
		t.Fatal(err)
	}
}
