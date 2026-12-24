package service

import (
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/sirupsen/logrus"
)

func TestServiceIsolation(t *testing.T) {
	create := func(duration time.Duration) *Service {
		db := testdb.Open(t)
		if err := db.AutoMigrate(&model.ShareRecord{}); err != nil {
			t.Fatal(err)
		}
		cfg := &config.Config{App: config.App{TokenExpire: duration}}
		return New(cfg, db, logrus.New(), jwt.NewJwt("", time.Hour), lock.NewLocal())
	}
	first, second := create(time.Hour), create(2*time.Hour)
	for i, s := range []*Service{first, second} {
		id := uint(i + 1)
		if err := s.ShareRecordService.Create(&model.ShareRecord{UserId: id}); err != nil {
			t.Fatal(err)
		}
		s.OauthService.SetOauthCache("same-code", &OauthCacheItem{UserId: id}, 60)
		defer s.OauthService.DeleteOauthCache("same-code")
	}
	for i, s := range []*Service{first, second} {
		id := uint(i + 1)
		if row := s.ShareRecordService.InfoById(1); row.UserId != id {
			t.Fatalf("instance %d received record for %d", id, row.UserId)
		}
		if item := s.OauthService.GetOauthCache("same-code"); item == nil || item.UserId != id {
			t.Fatalf("instance %d lost its authorization state", id)
		}
		if s.UserService.userTokenDuration() != time.Duration(id)*time.Hour {
			t.Fatal("session configuration crossed instances")
		}
	}
}
