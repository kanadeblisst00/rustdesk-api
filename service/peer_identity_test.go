package service

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func peerIdentityDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testdb.Open(t)
	if err := db.AutoMigrate(&model.Peer{}, &model.User{}, &model.UserToken{}); err != nil {
		t.Fatal(err)
	}
	previous, previousJWT := DB, Jwt
	DB, Jwt = db, nil
	t.Cleanup(func() { DB, Jwt = previous, previousJWT })
	return db
}

func TestPeerConcurrentFirstReport(t *testing.T) {
	for _, scenario := range []struct{ differentUUID, legacy bool }{{false, false}, {true, false}, {true, true}} {
		differentUUID := scenario.differentUUID
		name := "same identity"
		if differentUUID {
			name = "conflicting UUID"
		}
		if scenario.legacy {
			name = "initialize legacy UUID"
		}
		t.Run(name, func(t *testing.T) {
			db := peerIdentityDB(t)
			if scenario.legacy {
				if err := db.Create(&model.Peer{Id: "first-report", Alias: "admin-alias", GroupId: 7}).Error; err != nil {
					t.Fatal(err)
				}
			}
			user := &model.User{Username: "owner", Status: model.COMMON_STATUS_ENABLE}
			if err := db.Create(user).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&model.UserToken{UserId: user.Id, DeviceId: "first-report", DeviceUuid: "uuid-a",
				TokenDigest: "test-digest", ExpiredAt: time.Now().Add(time.Hour).Unix()}).Error; err != nil {
				t.Fatal(err)
			}
			// Hold both inserts until both requests have reached the write. This
			// deterministically exposes a lookup-before-insert implementation.
			var arrivals sync.WaitGroup
			arrivals.Add(2)
			if err := db.Callback().Create().Before("gorm:create").Register("test:concurrent_reports", func(tx *gorm.DB) {
				if tx.Statement.Table == "peers" {
					arrivals.Done()
					arrivals.Wait()
				}
			}); err != nil {
				t.Fatal(err)
			}
			reports := []*model.Peer{
				{Id: "first-report", Uuid: "uuid-a", Hostname: "host-a"},
				{Id: "first-report", Uuid: "uuid-a", Hostname: "host-b"},
			}
			if differentUUID {
				reports[1].Uuid = "uuid-b"
			}
			results := make(chan error, 2)
			for _, report := range reports {
				go func() { results <- (&PeerService{}).ReportDevice(report) }()
			}
			successes, conflicts := 0, 0
			for range reports {
				select {
				case err := <-results:
					switch {
					case err == nil:
						successes++
					case errors.Is(err, ErrPeerIdentityMismatch):
						conflicts++
					default:
						t.Errorf("report failed: %v", err)
					}
				case <-time.After(15 * time.Second):
					t.Fatal("concurrent reports did not complete")
				}
			}
			var stored []model.Peer
			if err := db.Where("id = ?", "first-report").Find(&stored).Error; err != nil {
				t.Fatal(err)
			}
			if len(stored) != 1 {
				t.Fatalf("stored %d devices for one ID (successes=%d, conflicts=%d)", len(stored), successes, conflicts)
			}
			if scenario.legacy && (stored[0].Alias != "admin-alias" || stored[0].GroupId != 7) {
				t.Fatal("initializing the UUID overwrote administrator fields")
			}
			if stored[0].Uuid == "uuid-a" && (stored[0].UserId != user.Id || !stored[0].SessionBound) {
				t.Fatal("the unique device was not reconciled with its active session")
			}
			if stored[0].Uuid != "uuid-a" && (stored[0].UserId != 0 || stored[0].SessionBound) {
				t.Fatal("a different UUID inherited session ownership")
			}
			if differentUUID {
				if successes != 1 || conflicts != 1 {
					t.Fatalf("successes=%d conflicts=%d; want 1 of each", successes, conflicts)
				}
				if (stored[0].Uuid == "uuid-a" && stored[0].Hostname != "host-a") ||
					(stored[0].Uuid == "uuid-b" && stored[0].Hostname != "host-b") {
					t.Fatal("rejected identity changed the winning device metadata")
				}
			} else if successes != 2 || conflicts != 0 {
				t.Fatalf("successes=%d conflicts=%d; want 2 and 0", successes, conflicts)
			}
		})
	}
}

func TestPeerUniqueID(t *testing.T) {
	db := peerIdentityDB(t)
	peers := &PeerService{}
	first := &model.Peer{Id: "device-a", Uuid: "shared-uuid", UserId: 12, SessionBound: true}
	second := &model.Peer{Id: "device-b", Uuid: "shared-uuid", UserId: 42, SessionBound: true}
	for _, peer := range []*model.Peer{first, second} {
		if err := peers.Create(peer); err != nil {
			t.Fatalf("distinct IDs must be allowed to share a UUID: %v", err)
		}
	}
	for _, uuid := range []string{"shared-uuid", "different-uuid"} {
		if err := peers.Create(&model.Peer{Id: first.Id, Uuid: uuid}); err == nil {
			t.Fatal("duplicate ID accepted by administrator create")
		}
	}
	if err := peers.Update(&model.Peer{RowId: second.RowId, Id: first.Id, Uuid: "changed", Alias: "changed"}); err == nil {
		t.Fatal("administrator rename produced a duplicate ID")
	}
	var unchanged model.Peer
	if err := db.First(&unchanged, "row_id = ?", second.RowId).Error; err != nil {
		t.Fatal(err)
	}
	if unchanged.Id != second.Id || unchanged.Uuid != second.Uuid || unchanged.UserId != second.UserId || !unchanged.SessionBound || unchanged.Alias != "" {
		t.Fatal("rejected rename changed the device or its owner")
	}
	for _, report := range []*model.Peer{nil, {Id: "", Uuid: "uuid"}, {Id: "  ", Uuid: "uuid"}, {Id: "id", Uuid: ""}} {
		if err := peers.ReportDevice(report); err == nil {
			t.Fatal("incomplete report identity was accepted")
		}
	}
	var count int64
	if err := db.Model(&model.Peer{}).Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("unexpected device count %d: %v", count, err)
	}
}
