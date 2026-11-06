package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func batchTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testdb.Open(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous })
	if err := db.AutoMigrate(&model.AddressBook{}, &model.Tag{}, &model.Peer{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestDefaultAddressBookBatchMetadata(t *testing.T) {
	db := batchTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const count = 1001
	input := make([]*model.AddressBook, count)
	devices := make([]model.Peer, count)
	for i := range input {
		id := fmt.Sprintf("batch-%04d", i)
		input[i] = &model.AddressBook{Id: id, UserId: 999, CollectionId: 999}
		devices[i] = model.Peer{Id: id, Hostname: "reported-host", Username: "reported-user", Os: "Linux"}
	}
	input[0].Hostname = "client-host"
	// Missing devices must remain valid address-book entries.
	if err := db.CreateInBatches(devices[:count-1], 25).Error; err != nil {
		t.Fatal(err)
	}
	for _, protected := range []*model.AddressBook{syncBook(input[0].Id, 2, 0), syncBook(input[0].Id, 1, 7)} {
		if err := db.Create(protected).Error; err != nil {
			t.Fatal(err)
		}
	}
	queries, creates, deletes := 0, 0, 0
	if err := db.Callback().Query().After("gorm:query").Register("test:peer_queries", func(tx *gorm.DB) {
		if tx.Statement.Table == "peers" {
			queries++
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().After("gorm:create").Register("test:book_creates", func(tx *gorm.DB) {
		if tx.Statement.Table == "address_books" {
			creates++
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Delete().After("gorm:delete").Register("test:book_deletes", func(tx *gorm.DB) {
		if tx.Statement.Table == "address_books" {
			deletes++
		}
	}); err != nil {
		t.Fatal(err)
	}
	s := &AddressBookService{}
	if err := s.SyncDefaultAddressBook(ctx, input, nil, 1); err != nil {
		t.Fatal(err)
	}
	var stored []model.AddressBook
	if err := db.Where("user_id = 1 AND collection_id = 0").Order("id").Find(&stored).Error; err != nil || len(stored) != count {
		t.Fatalf("stored %d entries: %v", len(stored), err)
	}
	for i, row := range stored {
		if row.UserId != 1 || row.CollectionId != 0 {
			t.Fatal("batch write trusted client ownership")
		}
		if i == count-1 {
			if row.Username != "" || row.Platform != "" {
				t.Fatal("missing device received another device's metadata")
			}
		} else if row.Username != "reported-user" || row.Platform != "Linux" ||
			(i == 0 && row.Hostname != "client-host") || (i > 0 && row.Hostname != "reported-host") {
			t.Fatalf("incorrect metadata for %s", row.Id)
		}
	}
	if input[1].Hostname != "" || input[1].RowId != 0 || input[1].UserId != 999 {
		t.Fatal("sync mutated its input")
	}
	if err := s.SyncDefaultAddressBook(ctx, nil, nil, 1); err != nil {
		t.Fatal(err)
	}
	var remaining int64
	if err := db.Model(&model.AddressBook{}).Where("user_id = 1 AND collection_id = 0").Count(&remaining).Error; err != nil || remaining != 0 {
		t.Fatalf("delete left %d rows: %v", remaining, err)
	}
	var protected []model.AddressBook
	if err := db.Find(&protected).Error; err != nil || len(protected) != 2 {
		t.Fatalf("lost protected rows: %d, %v", len(protected), err)
	}
	for _, row := range protected {
		if row.Hostname != "host" || row.Username != "user" {
			t.Fatal("modified protected row")
		}
	}
	t.Logf("%d entries: metadata SELECT=%d INSERT=%d DELETE=%d", count, queries, creates, deletes)
	if queries > 3 || creates > 41 || deletes > 3 {
		t.Errorf("sync issued per-device SQL: SELECT=%d INSERT=%d DELETE=%d", queries, creates, deletes)
	}
}

func TestDefaultAddressBookBatchRollback(t *testing.T) {
	for _, operation := range []string{"metadata", "insert", "delete"} {
		t.Run(operation, func(t *testing.T) {
			db := batchTestDB(t)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			original := make([]*model.AddressBook, 502)
			for i := range original {
				original[i] = syncBook(fmt.Sprintf("old-%04d", i), 1, 0)
			}
			if err := db.CreateInBatches(original, 25).Error; err != nil {
				t.Fatal(err)
			}
			// Update a retained row, add enough rows for several insert batches,
			// then delete enough rows for several delete batches.
			input := []*model.AddressBook{syncBook(original[0].Id, 1, 0)}
			input[0].Alias = "changed"
			for i := 0; i < 26; i++ {
				input = append(input, &model.AddressBook{Id: fmt.Sprintf("new-%04d", i)})
			}
			injected := errors.New("injected batch failure")
			calls := 0
			fail := func(tx *gorm.DB) {
				if operation == "metadata" {
					if tx.Statement.Table == "peers" {
						tx.AddError(injected)
					}
					return
				}
				if tx.Statement.Table == "address_books" {
					calls++
					if calls == 2 {
						tx.AddError(injected)
					}
				}
			}
			var err error
			switch operation {
			case "metadata":
				err = db.Callback().Query().Before("gorm:query").Register("test:fail", fail)
			case "insert":
				err = db.Callback().Create().Before("gorm:create").Register("test:fail", fail)
			case "delete":
				err = db.Callback().Delete().Before("gorm:delete").Register("test:fail", fail)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := (&AddressBookService{}).SyncDefaultAddressBook(ctx, input, nil, 1); !errors.Is(err, injected) {
				t.Fatalf("expected injected error, got %v", err)
			}
			var rows []model.AddressBook
			if err := db.Order("row_id").Find(&rows).Error; err != nil || len(rows) != len(original) {
				t.Fatalf("partial transaction left %d rows: %v", len(rows), err)
			}
			for i, row := range rows {
				if row.Id != original[i].Id || row.Alias != "" {
					t.Fatal("transaction did not restore original rows")
				}
			}
		})
	}
}
