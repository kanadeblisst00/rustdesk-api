package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/sirupsen/logrus"
)

func TestSessionPasswordRace(t *testing.T) {
	db := testdb.Open(t)
	if err := db.AutoMigrate(&model.User{}, &model.LoginLog{}, &model.UserToken{}, &model.Peer{}); err != nil {
		t.Fatal(err)
	}
	users := New(&config.Config{}, db, logrus.New(), jwt.NewJwt("", time.Hour), nil).UserService
	user := model.User{Username: "concurrent"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	peer := model.Peer{Id: "device", Uuid: "identity"}
	if err := db.Create(&peer).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	session := users.Issue(ctx, &user, &model.LoginLog{DeviceId: peer.Id, Uuid: peer.Uuid})
	if session == nil {
		t.Fatal("session missing")
	}
	ready := make(chan struct{})
	results := make(chan error, 2)
	for _, password := range []string{"first-password", "second-password"} {
		go func(snapshot model.User) {
			<-ready
			results <- users.ChangePassword(&snapshot, password)
		}(user)
	}
	close(ready)
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, errCredentialsChanged) || b == nil && errors.Is(a, errCredentialsChanged)) {
		t.Fatalf("expected one successful change and one stale update: %v %v", a, b)
	}
	if _, err := users.Authenticate(ctx, session.Token); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("stale session: %v", err)
	}
	if token := users.Issue(ctx, &user, &model.LoginLog{}); token != nil {
		t.Fatal("stale credentials issued a fresh session")
	}
	var stored model.Peer
	if err := db.First(&stored, peer.RowId).Error; err != nil || stored.SessionBound || stored.UserId != 0 {
		t.Fatalf("device remained bound: %d %v", stored.UserId, err)
	}
}
