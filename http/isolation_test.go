package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/sirupsen/logrus"
)

func TestRouterIsolation(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	previous := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() {
		gin.SetMode(previous)
		if err := os.Chdir(dir); err != nil {
			t.Error(err)
		}
	})
	makeRouter := func(lang string, limit int64) (*gin.Engine, string) {
		rt := &app.Runtime{Logger: logrus.New(), Localizer: app.NewLocalizer("resources", lang), Validator: app.NewValidator(lang)}
		rt.Logger.SetOutput(io.Discard)
		rt.Config.Gin.ResourcesPath = "resources"
		rt.Config.Gin.MaxBodyBytes = limit
		rt.LoginLimiter = utils.NewLoginLimiter(utils.SecurityPolicy{BanThreshold: 1, CaptchaThreshold: -1})
		db := testdb.Open(t)
		if err := db.AutoMigrate(&model.User{}, &model.UserToken{}, &model.LoginLog{}); err != nil {
			t.Fatal(err)
		}
		rt.Services = service.New(&rt.Config, db, rt.Logger, jwt.NewJwt("", time.Hour), lock.NewLocal())
		user := &model.User{Username: lang}
		if err := db.Create(user).Error; err != nil {
			t.Fatal(err)
		}
		session := rt.Services.UserService.Issue(context.Background(), user, &model.LoginLog{})
		if session == nil {
			t.Fatal("session missing")
		}
		return newRouter(rt), session.Token
	}
	first, tokenA := makeRouter("en", 8)
	second, tokenB := makeRouter("fr", 1024)
	call := func(router *gin.Engine, method, path, token, body string) (int, int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("api-token", token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var res struct {
			Code    int
			Message string
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return rec.Code, res.Code, res.Message
	}
	for _, tc := range []struct {
		router                  *gin.Engine
		own, foreign, needLogin string
	}{
		{first, tokenA, tokenB, "Please log in first."},
		{second, tokenB, tokenA, "Veuillez d'abord vous connecter."},
	} {
		if status, code, _ := call(tc.router, "GET", "/api/admin/user/current", tc.own, ""); status != 200 || code != 0 {
			t.Fatalf("own token rejected %d %d", status, code)
		}
		if status, code, msg := call(tc.router, "GET", "/api/admin/user/current", tc.foreign, ""); status != 200 || code != 403 || msg != tc.needLogin {
			t.Fatalf("wrong scope or locale: %d %d %q", status, code, msg)
		}
	}
	if status, _, _ := call(first, "POST", "/api/admin/login", "", "123456789"); status != 413 {
		t.Fatalf("body limit returned %d", status)
	}
	call(first, "POST", "/api/admin/login", "", "{")
	if _, code, _ := call(first, "POST", "/api/admin/login", "", "{"); code != 423 {
		t.Fatalf("expected ban: %d", code)
	}
	if _, code, _ := call(second, "POST", "/api/admin/login", "", "123456789"); code != 101 {
		t.Fatalf("request limit or ban crossed instances: %d", code)
	}
}
