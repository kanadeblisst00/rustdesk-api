package service

import (
	"context"
	"errors"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func TestScopedRecords(t *testing.T) {
	db := testdb.Open(t)
	if err := db.AutoMigrate(&model.ShareRecord{}, &model.LoginLog{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	shares := &ShareRecordService{db}
	logs := &LoginLogService{db}
	rows := make([]model.ShareRecord, 502)
	var ids []uint
	for i := range rows {
		rows[i].UserId = 7
	}
	rows[501].UserId = 8
	if err := db.CreateInBatches(&rows, 25).Error; err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		ids = append(ids, r.Id)
	}
	for _, bad := range [][]uint{ids, {ids[0], ids[0]}, {ids[0], 99999}, nil} {
		if err := shares.BatchDelete(ctx, OwnedBy(7), bad); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("mixed batch: %v", err)
		}
	}
	page, err := shares.List(ctx, OwnedBy(7), 2, 2)
	if err != nil || page.Total != 501 || len(page.ShareRecords) != 2 || page.ShareRecords[0].Id != ids[2] {
		t.Fatalf("page or rollback: %+v %v", page, err)
	}
	empty, err := shares.List(ctx, OwnerScope{}, 1, 20)
	if err != nil || empty.Total != 0 {
		t.Fatalf("empty scope: %+v %v", empty, err)
	}
	if err := shares.BatchDelete(ctx, OwnedBy(7), ids[:501]); err != nil {
		t.Fatal(err)
	}
	if err := shares.Delete(ctx, OwnedBy(7), ids[501]); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
	if err := shares.Delete(ctx, Managed(0), ids[501]); err != nil {
		t.Fatal(err)
	}

	entries := []model.LoginLog{{UserId: 7}, {UserId: 8}, {UserId: 7}}
	if err := db.Create(&entries).Error; err != nil {
		t.Fatal(err)
	}
	list, err := logs.List(ctx, OwnedBy(7), 0, 0)
	if err != nil || list.Total != 2 || list.LoginLogs[0].Id != entries[2].Id {
		t.Fatalf("order: %+v %v", list, err)
	}
	if err := logs.BatchDelete(ctx, OwnedBy(7), []uint{entries[0].Id, entries[1].Id}); err != nil {
		t.Fatal(err)
	}
	if err := logs.Delete(ctx, OwnedBy(7), entries[0].Id); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
	for _, test := range []struct {
		scope OwnerScope
		want  int64
	}{{OwnedBy(7), 1}, {OwnedBy(8), 1}, {Managed(7), 2}, {Managed(0), 3}} {
		got, err := logs.List(ctx, test.scope, 1, 10)
		if err != nil || got.Total != test.want {
			t.Fatalf("log visibility: %+v %v", got, err)
		}
	}
	if err := logs.Delete(ctx, Managed(0), entries[0].Id); err != nil {
		t.Fatal(err)
	}
	list, err = logs.List(ctx, Managed(0), 1, 10)
	if err != nil || list.Total != 2 {
		t.Fatalf("hard deletion: %+v %v", list, err)
	}
}

func TestPaginationErrors(t *testing.T) {
	db := testdb.Open(t)
	if err := db.AutoMigrate(&model.ShareRecord{}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []*gorm.DB{
		db.Model(&model.ShareRecord{}).Where("missing_filter = ?", 1),
		db.Model(&model.ShareRecord{}).Order("missing_order_column"),
	} {
		var rows []model.ShareRecord
		if _, err := readPage(q, 1, 10, &rows); err == nil {
			t.Fatal("database failure returned as an empty page")
		}
	}
}
