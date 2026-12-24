package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/sirupsen/logrus"
)

func TestOAuthLoginTransitions(t *testing.T) {
	db := testdb.Open(t)
	// Deliberately omit login logs to exercise a failed session transaction.
	if err := db.AutoMigrate(&model.User{}, &model.UserToken{}, &model.UserThird{}, &model.Oauth{}); err != nil {
		t.Fatal(err)
	}
	app := New(&config.Config{}, db, logrus.New(), jwt.NewJwt("", time.Hour), lock.NewLocal())
	users, oauth := app.UserService, app.OauthService
	user := model.User{Username: "existing", Email: "user@example.test"}
	enabled := true
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Oauth{Op: "github", OauthType: model.OauthTypeGithub, AutoRegister: &enabled}).Error; err != nil {
		t.Fatal(err)
	}
	identity := &model.OauthUser{OpenId: "id", Email: "USER@example.test"}
	login := &OauthCacheItem{Op: "github", Action: OauthActionTypeLogin}
	oauth.SetOauthCache("expired", login, 0)
	if _, err := users.applyIdentity("expired", identity); !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("expired callback: %v", err)
	}
	oauth.SetOauthCache("login", login, 300)
	defer oauth.DeleteOauthCache("login")
	if outcome, err := users.applyIdentity("login", identity); err != nil || outcome != CallbackNeedsBinding {
		t.Fatalf("same email: %v %v", outcome, err)
	}
	if _, err := users.applyIdentity("login", identity); err == nil {
		t.Fatal("accepted duplicate callback")
	}
	if res, err := users.PollLogin(context.Background(), LoginPoll{Code: "login"}); err != nil || res.Session != nil || res.User != nil {
		t.Fatalf("expected pending login: %v", err)
	}
	oauth.SetOauthCache("bind", &OauthCacheItem{Action: OauthActionTypeBind, Op: "github", UserId: user.Id}, 300)
	if outcome, err := users.applyIdentity("bind", identity); err != nil || outcome != CallbackBound || oauth.GetOauthCache("bind") != nil {
		t.Fatalf("bind: %v %v", outcome, err)
	}
	login.WebAdmin = true
	oauth.SetOauthCache("admin", login, 300)
	if outcome, err := users.applyIdentity("admin", identity); err != nil || outcome != CallbackAdmin {
		t.Fatalf("admin: %v %v", outcome, err)
	}
	poll := LoginPoll{Code: "admin", WebAdmin: true}
	if _, err := users.PollLogin(context.Background(), poll); !errors.Is(err, ErrSessionIssue) {
		t.Fatalf("missing login logs: %v", err)
	}
	if _, err := users.PollLogin(context.Background(), poll); !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("replay after failure: %v", err)
	}
	var count int64
	if err := db.Model(&model.UserToken{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("orphaned sessions: %d %v", count, err)
	}
}
