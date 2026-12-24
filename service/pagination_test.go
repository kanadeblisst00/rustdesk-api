package service

import (
	"context"
	"strings"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func TestPaginationBoundsAndMetadata(t *testing.T) {
	db := testdb.Open(t)
	if err := db.AutoMigrate(&model.AddressBookCollection{}, &model.AddressBook{}); err != nil {
		t.Fatal(err)
	}
	for _, values := range [][2]uint{{0, 0}, {1, 100}, {^uint(0), ^uint(0)}} {
		page, size := NormalizePagination(values[0], values[1])
		if page < 1 || page > MaxPage || size < 1 || size > MaxPageSize {
			t.Fatalf("invalid bounds: %d/%d", page, size)
		}
		sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
			return tx.Scopes(Paginate(values[0], values[1])).Find(&[]model.AddressBook{})
		})
		if !strings.Contains(sql, "LIMIT") || !strings.Contains(sql, "ORDER BY") || strings.Contains(sql, "OFFSET -") {
			t.Fatalf("unbounded or unordered SQL: %s", sql)
		}
		res, err := (&AddressBookService{db: db}).List(context.Background(), Managed(0), values[0], values[1], AddressFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Page != int64(page) || res.PageSize != int64(size) {
			t.Fatalf("metadata differs from applied pagination: %+v", res)
		}
	}
}

func TestPaginationOwnerAndCollection(t *testing.T) {
	db := testdb.Open(t)
	if err := db.AutoMigrate(&model.AddressBookCollection{}, &model.AddressBook{}, &model.Tag{}, &model.Peer{}, &model.AddressBookCollectionRule{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	books := &AddressBookService{db}
	tags := &TagService{db}
	devices := &PeerService{db: db}
	col := &model.AddressBookCollection{UserId: 7, Name: "Team"}
	if err := db.Create(col).Error; err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{
		syncBook("A", 7, 0), syncBook("B", 7, col.Id), syncBook("C", 8, 0),
		&model.Tag{Name: "primary", UserId: 7}, &model.Tag{Name: "other", UserId: 7, CollectionId: col.Id}, &model.Tag{Name: "hidden", UserId: 8},
		&model.Peer{Id: "A", UserId: 7, Hostname: "alpha", Alias: "first"}, &model.Peer{Id: "B", UserId: 8, Hostname: "beta", Alias: "second"},
		&model.AddressBookCollectionRule{UserId: 7, CollectionId: col.Id, ToId: 8, Rule: 1},
	} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	zero, negative, selected := 0, -1, int(col.Id)
	for _, tc := range []struct {
		scope  OwnerScope
		filter *int
		want   int64
	}{
		{OwnedBy(7).WithFilter(8), nil, 2}, {OwnedBy(7), &negative, 2}, {OwnedBy(7), &zero, 1}, {Managed(0), &zero, 2}, {Managed(0).WithFilter(8), nil, 1}, {OwnedBy(7), &selected, 1},
	} {
		result, err := books.List(ctx, tc.scope, 1, 10, AddressFilter{CollectionID: tc.filter})
		if err != nil || result.Total != tc.want || int64(len(result.AddressBooks)) != tc.want {
			t.Fatalf("addresses: %+v %v", result, err)
		}
		labels, err := tags.List(ctx, tc.scope, 1, 10, tc.filter)
		if err != nil || labels.Total != tc.want || int64(len(labels.Tags)) != tc.want {
			t.Fatalf("tags: %+v %v", labels, err)
		}
		if tc.filter == &selected {
			for _, c := range []*model.AddressBookCollection{result.AddressBooks[0].Collection, labels.Tags[0].Collection} {
				if c == nil || c.Name != "Team" || c.UserId != 0 {
					t.Fatalf("unexpected collection projection: %+v", c)
				}
			}
		}
	}
	for _, scope := range []OwnerScope{OwnedBy(7), Managed(0)} {
		result, err := devices.List(ctx, scope, 1, 10, PeerFilter{Alias: "second"})
		if err != nil || result.Total != 1 || result.Peers[0].UserId != map[bool]uint{true: 8, false: 7}[scope.managed] {
			t.Fatalf("devices: %+v %v", result, err)
		}
	}
	list, err := devices.SimpleData(ctx, []string{"A"})
	if err != nil || list.Total != 1 || list.Peers[0].Hostname != "" {
		t.Fatalf("device projection: %+v %v", list, err)
	}
	rules, err := books.ListRules(ctx, OwnedBy(8), 1, 10, selected)
	if err != nil || rules.Total != 0 {
		t.Fatalf("foreign rules: %+v %v", rules, err)
	}
}
