package service

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/model/custom_types"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func syncTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sync.sqlite")), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&model.AddressBook{}, &model.Tag{}, &model.Peer{}, &model.AddressBookCollectionRule{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func syncBook(id string, user, collection uint) *model.AddressBook {
	return &model.AddressBook{Id: id, UserId: user, CollectionId: collection, Username: "user", Hostname: "host", Platform: "Linux", Tags: custom_types.AutoJson(`[]`)}
}

func TestDefaultAddressBookScopeAndZeroValues(t *testing.T) {
	db := syncTestDB(t)
	original := syncBook("same", 1, 0)
	original.Alias = "old"
	original.ForceAlwaysRelay = true
	otherCollection, otherUser := syncBook("same", 1, 7), syncBook("same", 2, 0)
	for _, peer := range []*model.AddressBook{original, otherCollection, otherUser} {
		if err := db.Create(peer).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tag := range []*model.Tag{{UserId: 1, Name: "old"}, {UserId: 1, CollectionId: 7, Name: "named"}, {UserId: 2, Name: "other"}} {
		if err := db.Create(tag).Error; err != nil {
			t.Fatal(err)
		}
	}
	input := syncBook("same", 999, 999)
	input.RowId = otherUser.RowId
	colors := map[string]uint{"new": 0}
	if err := (&AddressBookService{db: db}).SyncDefaultAddressBook(context.Background(), []*model.AddressBook{input}, colors, 1); err != nil {
		t.Fatal(err)
	}
	var rows []model.AddressBook
	if err := db.Order("row_id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].RowId != original.RowId || rows[0].UserId != 1 || rows[0].CollectionId != 0 || rows[0].Alias != "" || rows[0].ForceAlwaysRelay || rows[1].CollectionId != 7 || rows[2].UserId != 2 {
		t.Fatalf("scope/zero values changed incorrectly: %+v", rows)
	}
	var tags []model.Tag
	if err := db.Find(&tags).Error; err != nil {
		t.Fatal(err)
	}
	if len(tags) != 3 || len(colors) != 1 {
		t.Fatalf("tag scope or input map changed: %+v / %v", tags, colors)
	}
	var protected int64
	db.Model(&model.Tag{}).Where("collection_id = 7 OR user_id = 2").Count(&protected)
	if protected != 2 {
		t.Fatalf("lost protected tags: %d", protected)
	}
}

func TestDefaultAddressBookFailuresRollBack(t *testing.T) {
	for _, failure := range []struct{ table, operation string }{{"address_books", "UPDATE"}, {"address_books", "INSERT"}, {"address_books", "DELETE"}, {"tags", "DELETE"}, {"tags", "INSERT"}} {
		t.Run(failure.table+failure.operation, func(t *testing.T) {
			db := syncTestDB(t)
			for _, peer := range []*model.AddressBook{syncBook("keep", 1, 0), syncBook("remove", 1, 0)} {
				if err := db.Create(peer).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Create(&model.Tag{Name: "old", UserId: 1}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(fmt.Sprintf("CREATE TRIGGER fail_sync BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'injected'); END", failure.operation, failure.table)).Error; err != nil {
				t.Fatal(err)
			}
			keep := syncBook("keep", 1, 0)
			keep.Alias = "changed"
			err := (&AddressBookService{db: db}).SyncDefaultAddressBook(context.Background(), []*model.AddressBook{keep, syncBook("new", 1, 0)}, map[string]uint{"new": 1}, 1)
			if err == nil {
				t.Fatal("failed write reported success")
			}
			var rows []model.AddressBook
			if err := db.Order("id").Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			if len(rows) != 2 || rows[0].Id != "keep" || rows[0].Alias != "" || rows[1].Id != "remove" {
				t.Fatalf("partial address write: %+v", rows)
			}
			var tags []model.Tag
			if err := db.Find(&tags).Error; err != nil {
				t.Fatal(err)
			}
			if len(tags) != 1 || tags[0].Name != "old" {
				t.Fatalf("partial tag write: %+v", tags)
			}
		})
	}
}

func TestDefaultAddressBookCompleteSnapshot(t *testing.T) {
	db := syncTestDB(t)
	var rows []*model.AddressBook
	for i := 0; i < 1001; i++ {
		rows = append(rows, syncBook(fmt.Sprint(i), 1, 0))
	}
	if err := db.CreateInBatches(rows, 50).Error; err != nil {
		t.Fatal(err)
	}
	peers, _, err := (&AddressBookService{db: db}).DefaultAddressBook(context.Background(), 1)
	if err != nil || len(peers) != 1001 {
		t.Fatalf("truncated snapshot: %d / %v", len(peers), err)
	}
	if err := (&AddressBookService{db: db}).SyncDefaultAddressBook(context.Background(), peers, nil, 1); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&model.AddressBook{}).Count(&n)
	if n != 1001 {
		t.Fatalf("round trip lost rows: %d", n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (&AddressBookService{db: db}).SyncDefaultAddressBook(ctx, nil, nil, 1); err == nil {
		t.Fatal("canceled operation succeeded")
	}
}

func TestDefaultAddressBookMetadataUsesTransaction(t *testing.T) {
	db := syncTestDB(t)
	if err := db.Create(&model.Peer{Id: "new", Hostname: "reported", Username: "user", Os: "Linux"}).Error; err != nil {
		t.Fatal(err)
	}
	// The connection pool has one connection; querying the outer DB here would hang.
	ctx, cancel := context.WithTimeout(context.Background(), 5e9)
	defer cancel()
	if err := (&AddressBookService{db: db}).SyncDefaultAddressBook(ctx, []*model.AddressBook{{Id: "new"}}, nil, 1); err != nil {
		t.Fatal(err)
	}
	var peer model.AddressBook
	if err := db.First(&peer).Error; err != nil {
		t.Fatal(err)
	}
	if peer.Hostname != "reported" {
		t.Fatalf("metadata missing: %+v", peer)
	}
}

func TestDeleteCollectionRollsBack(t *testing.T) {
	db := syncTestDB(t)
	collection := &model.AddressBookCollection{UserId: 1, Name: "named"}
	if err := db.Create(collection).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(syncBook("device", 1, collection.Id)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.AddressBookCollectionRule{CollectionId: collection.Id, UserId: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER fail_collection BEFORE DELETE ON address_books BEGIN SELECT RAISE(ABORT, 'injected'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := (&AddressBookService{db: db}).DeleteCollection(context.Background(), Managed(0), collection.Id); err == nil {
		t.Fatal("failed deletion reported success")
	}
	var n int64
	db.Model(&model.AddressBookCollectionRule{}).Count(&n)
	if n != 1 {
		t.Fatal("rules did not roll back")
	}
}
