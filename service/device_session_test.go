package service

import (
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDeviceSessionOwnership(t *testing.T) {
	previousDB, previousConfig, previousLogger, previousJWT := DB, Config, Logger, Jwt
	t.Cleanup(func() { DB, Config, Logger, Jwt = previousDB, previousConfig, previousLogger, previousJWT })
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "devices.sqlite")+"?_busy_timeout=5000"),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	DB, Config, Logger, Jwt = db, &config.Config{}, logrus.New(), jwt.NewJwt("", time.Hour)
	Logger.SetOutput(io.Discard)
	if err := db.AutoMigrate(&model.Peer{}, &model.User{}, &model.UserToken{}, &model.LoginLog{}); err != nil {
		t.Fatal(err)
	}
	users, peers := &UserService{}, &PeerService{}
	first, second := &model.User{Username: "first"}, &model.User{Username: "second"}
	if err := db.Create(&[]*model.User{first, second}).Error; err != nil {
		t.Fatal(err)
	}
	createPeer := func(t *testing.T, id, uuid string, owner uint) *model.Peer {
		t.Helper()
		peer := &model.Peer{Id: id, Uuid: uuid, UserId: owner}
		if err := db.Create(peer).Error; err != nil {
			t.Fatal(err)
		}
		return peer
	}
	login := func(t *testing.T, user *model.User, id, uuid string) *model.UserToken {
		t.Helper()
		entry := &model.LoginLog{UserId: user.Id, DeviceId: id, Uuid: uuid}
		token := users.Login(user, entry)
		if token == nil {
			t.Fatal("login did not issue a session")
		}
		if entry.UserTokenId != token.Id {
			t.Fatal("login log does not reference the issued token")
		}
		return token
	}
	owner := func(t *testing.T, id string, want uint, sessionBound bool) {
		t.Helper()
		peer := peers.FindById(id)
		if peer.RowId == 0 || peer.UserId != want || peer.SessionBound != sessionBound {
			t.Fatalf("%s owner = %d, session bound = %t, want %d and %t", id, peer.UserId, peer.SessionBound, want, sessionBound)
		}
	}

	t.Run("matched device and active owner", func(t *testing.T) {
		createPeer(t, "device-a", "shared-uuid", 0)
		createPeer(t, "device-b", "shared-uuid", 0)
		login(t, second, "", "shared-uuid")
		login(t, second, "wrong-id", "shared-uuid")
		owner(t, "device-a", 0, false)
		owner(t, "device-b", 0, false)

		a1 := login(t, first, "device-a", "shared-uuid")
		a2 := login(t, first, "device-a", "shared-uuid")
		b := login(t, second, "device-b", "shared-uuid")
		waiting := login(t, second, "device-a", "shared-uuid")
		if remaining := time.Until(time.Unix(a1.ExpiredAt, 0)); remaining < 6*24*time.Hour || remaining > 7*24*time.Hour {
			t.Fatalf("default session expiry = %v", remaining)
		}
		owner(t, "device-a", first.Id, true)
		owner(t, "device-b", second.Id, true)
		if err := users.Logout(first, a1.Token); err != nil {
			t.Fatal(err)
		}
		owner(t, "device-a", first.Id, true)
		if err := users.DeleteToken(a2); err != nil {
			t.Fatal(err)
		}
		owner(t, "device-a", second.Id, true)
		if err := users.BatchDeleteUserToken([]uint{waiting.Id}); err != nil {
			t.Fatal(err)
		}
		owner(t, "device-a", 0, false)
		owner(t, "device-b", second.Id, true)
		if user, _ := users.InfoByAccessToken(b.Token); user.Id != second.Id {
			t.Fatal("another device's token was revoked")
		}
		newA := login(t, second, "device-a", "shared-uuid")
		if err := users.BatchDeleteUserToken([]uint{b.Id, newA.Id}); err != nil {
			t.Fatal(err)
		}
		owner(t, "device-a", 0, false)
		owner(t, "device-b", 0, false)
	})

	t.Run("persistent owner and delayed system report", func(t *testing.T) {
		createPeer(t, "persistent-device", "persistent-uuid", first.Id)
		token := login(t, second, "persistent-device", "persistent-uuid")
		if err := users.Logout(second, token.Token); err != nil {
			t.Fatal(err)
		}
		owner(t, "persistent-device", first.Id, false)

		old := login(t, first, "late-device", "late-uuid")
		if err := users.Logout(first, old.Token); err != nil {
			t.Fatal(err)
		}
		if err := peers.ReportDevice(&model.Peer{Id: "late-device", Uuid: "late-uuid"}); err != nil {
			t.Fatal(err)
		}
		owner(t, "late-device", 0, false)

		login(t, first, "not-yet-reported", "active-uuid")
		if err := peers.ReportDevice(&model.Peer{Id: "not-yet-reported", Uuid: "active-uuid"}); err != nil {
			t.Fatal(err)
		}
		owner(t, "not-yet-reported", first.Id, true)
	})

	t.Run("concurrent logout and expiring sessions", func(t *testing.T) {
		device := createPeer(t, "parallel-device", "parallel-uuid", 0)
		a := login(t, first, device.Id, device.Uuid)
		b := login(t, first, device.Id, device.Uuid)
		var wait sync.WaitGroup
		result := make(chan error, 2)
		for _, token := range []string{a.Token, b.Token} {
			wait.Add(1)
			go func() {
				defer wait.Done()
				result <- users.Logout(first, token)
			}()
		}
		wait.Wait()
		close(result)
		for err := range result {
			if err != nil {
				t.Fatal(err)
			}
		}
		owner(t, device.Id, 0, false)

		token := login(t, first, device.Id, device.Uuid)
		if err := db.Model(token).Update("expired_at", time.Now().Add(-time.Minute).Unix()).Error; err != nil {
			t.Fatal(err)
		}
		if err := peers.TouchReportedPeer(device, "192.0.2.2", time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		owner(t, device.Id, 0, false)
	})

	t.Run("device deletion scopes revocation", func(t *testing.T) {
		a := createPeer(t, "deleted-device", "same-machine", 0)
		b := createPeer(t, "surviving-device", "same-machine", 0)
		removed := login(t, first, a.Id, a.Uuid)
		retained := login(t, first, b.Id, b.Uuid)
		if err := peers.Delete(a); err != nil {
			t.Fatal(err)
		}
		if user, _ := users.InfoByAccessToken(removed.Token); user.Id != 0 {
			t.Fatal("deleted device still has an active token")
		}
		if user, _ := users.InfoByAccessToken(retained.Token); user.Id != first.Id {
			t.Fatal("shared UUID caused revocation on another device")
		}
	})
}
