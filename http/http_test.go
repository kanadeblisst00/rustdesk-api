package http

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type loginCaptcha struct{ utils.B64StringCaptchaProvider }

func (loginCaptcha) Generate() (string, string, string, error) {
	return "challenge", "abcd", "abcd", nil
}

func TestAuthenticationRoutes(t *testing.T) {
	mode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(mode) })
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(originalDir); err != nil {
			t.Error(err)
		}
	})

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.UserToken{}, &model.LoginLog{}, &model.ServerCmd{},
		&model.Oauth{}, &model.UserThird{}, &model.Group{}, &model.Peer{}, &model.AuditConn{}, &model.AuditFile{}, &model.AuditReceipt{}); err != nil {
		t.Fatal(err)
	}

	rt := &app.Runtime{}
	config.Init(&rt.Config, config.DefaultConfig)
	rt.Config.Gin.Mode = gin.TestMode
	rt.Config.Gin.TrustProxy = ""
	rt.Config.App.WebSso = true
	rt.Config.App.WebClient = 1
	rt.Config.App.AuditAllowedSources = "192.0.2.0/24,2001:db8::5"
	rt.Logger = logrus.New()
	rt.Logger.SetOutput(io.Discard)
	rt.Localizer = app.NewLocalizer(rt.Config.Gin.ResourcesPath, rt.Config.Lang)
	rt.Validator = app.NewValidator(rt.Config.Lang)
	rt.LoginLimiter = utils.NewLoginLimiter(utils.SecurityPolicy{
		CaptchaThreshold: rt.Config.App.CaptchaThreshold,
		BanThreshold:     rt.Config.App.BanThreshold,
	})
	if rt.Config.App.BanThreshold != 10 {
		t.Fatalf("default ban threshold = %d, want 10", rt.Config.App.BanThreshold)
	}
	signer := jwt.NewJwt("", time.Hour)
	rt.Services = service.New(&rt.Config, db, rt.Logger, signer, lock.NewLocal())
	handler := newRouter(rt)

	password, err := utils.EncryptPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	isAdmin, isUser := true, false
	admin := model.User{Username: "admin", Password: password, IsAdmin: &isAdmin}
	user := model.User{Username: "member", Password: password, IsAdmin: &isUser}
	if err := db.Create(&[]*model.User{&admin, &user}).Error; err != nil {
		t.Fatal(err)
	}

	type result struct {
		Code         int
		Error        string
		AccessToken  string `json:"access_token"`
		CacheControl string `json:"-"`
		Data         struct {
			Token       string
			List        json.RawMessage
			Captcha     struct{ ID, B64 string }
			NeedCaptcha bool `json:"need_captcha"`
			AutoOIDC    bool `json:"auto_oidc"`
			DisablePwd  bool `json:"disable_pwd"`
			Register    bool
		}
	}
	request := func(t *testing.T, method, path, body, token, ip, forwardedIP string) (int, result) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("api-token", token)
		req.Header.Set("X-Forwarded-For", forwardedIP)
		req.RemoteAddr = ip + ":8000"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var res result
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("%s %s returned invalid JSON: %s", method, path, rec.Body.String())
		}
		res.CacheControl = rec.Header().Get("Cache-Control")
		return rec.Code, res
	}
	login := func(t *testing.T, path, name, ip string) string {
		t.Helper()
		status, res := request(t, "POST", path,
			fmt.Sprintf(`{"username":%q,"password":"test-password"}`, name), "", ip, "")
		token := res.AccessToken
		if path == "/api/admin/login" {
			token = res.Data.Token
		}
		if status != stdhttp.StatusOK || res.Code != 0 || token == "" {
			t.Fatalf("login returned HTTP %d, code %d, error %q", status, res.Code, res.Error)
		}
		if res.CacheControl != "no-store" {
			t.Fatalf("%s login response is cacheable", path)
		}
		return token
	}

	t.Run("advertises the installed web client", func(t *testing.T) {
		const ip = "192.0.2.7"
		token := login(t, "/api/admin/login", "member", ip)
		t.Cleanup(func() {
			_, logout := request(t, "POST", "/api/admin/logout", "", token, ip, "")
			if logout.Code != 0 {
				t.Errorf("logout code = %d, want 0", logout.Code)
			}
		})
		resourcesPath, webClient := rt.Config.Gin.ResourcesPath, rt.Config.App.WebClient
		rt.Config.Gin.ResourcesPath = t.TempDir()
		t.Cleanup(func() {
			rt.Config.Gin.ResourcesPath = resourcesPath
			rt.Config.App.WebClient = webClient
		})

		check := func(enabled int, path string) {
			t.Helper()
			req := httptest.NewRequest("GET", "/api/admin/config/app", nil)
			req.RemoteAddr = ip + ":8000"
			req.Header.Set("api-token", token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			var res struct {
				Code int
				Data struct {
					Enabled int    `json:"web_client"`
					Path    string `json:"web_client_path"`
				}
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatal(err)
			}
			if rec.Code != stdhttp.StatusOK || res.Code != 0 || res.Data.Enabled != enabled || res.Data.Path != path {
				t.Fatalf("HTTP %d, code %d, web client %d at %q, want %d at %q",
					rec.Code, res.Code, res.Data.Enabled, res.Data.Path, enabled, path)
			}
		}

		check(1, "/webclient/")
		v2 := filepath.Join(rt.Config.Gin.ResourcesPath, "web2")
		if err := os.Mkdir(v2, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(v2, "index.html"), []byte("v2"), 0600); err != nil {
			t.Fatal(err)
		}
		check(1, "/webclient2/")
		rt.Config.App.WebClient = 0
		check(0, "")
	})

	t.Run("session list shows fingerprints and revokes by record ID", func(t *testing.T) {
		const ip = "192.0.2.8"
		adminToken := login(t, "/api/admin/login", "admin", ip)
		clientToken := login(t, "/api/login", "member", ip)
		memberToken := login(t, "/api/admin/login", "member", ip)
		path := fmt.Sprintf("/api/admin/user_token/list?user_id=%d&page=1&page_size=10", user.Id)
		_, denied := request(t, "GET", path, "", memberToken, ip, "")
		if denied.Code != stdhttp.StatusForbidden {
			t.Fatalf("member session list returned code %d, want 403", denied.Code)
		}
		_, res := request(t, "GET", path, "", adminToken, ip, "")
		if res.Code != 0 || res.CacheControl != "no-store" {
			t.Fatalf("session list returned code %d, cache control %q", res.Code, res.CacheControl)
		}
		var rows []struct {
			Id           uint   `json:"id"`
			UserId       uint   `json:"user_id"`
			ExpiredAt    int64  `json:"expired_at"`
			TokenPreview string `json:"token"`
		}
		if err := json.Unmarshal(res.Data.List, &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 {
			t.Fatalf("filtered session count = %d, want 2", len(rows))
		}
		ids := make([]uint, 0, len(rows))
		for _, token := range []string{clientToken, memberToken} {
			if bytes.Contains(res.Data.List, []byte(token)) {
				t.Fatal("session list exposed a bearer credential")
			}
			auth, err := rt.Services.UserService.Authenticate(context.Background(), token)
			if err != nil {
				t.Fatal(err)
			}
			stored := auth.Session
			sum := sha256.Sum256([]byte(token))
			if stored.Token != "" || stored.TokenDigest != hex.EncodeToString(sum[:]) {
				t.Fatal("session lookup did not return digest-only storage")
			}
			want := fmt.Sprintf("%x****%x", sum[:2], sum[2:4])
			var matched bool
			for _, row := range rows {
				if row.Id == stored.Id {
					if row.UserId != user.Id || row.ExpiredAt != stored.ExpiredAt || row.TokenPreview != want {
						t.Fatal("session list returned incorrect metadata or preview")
					}
					matched = true
				}
			}
			if !matched || stored.Id == 0 {
				t.Fatal("session list omitted a matching record")
			}
			ids = append(ids, stored.Id)
			_, replay := request(t, "GET", "/api/admin/user/current", "", want, ip, "")
			if replay.Code != stdhttp.StatusForbidden {
				t.Fatal("session fingerprint was accepted as a credential")
			}
			_, digestReplay := request(t, "GET", "/api/admin/user/current", "", stored.TokenDigest, ip, "")
			if digestReplay.Code != stdhttp.StatusForbidden {
				t.Fatal("stored digest was accepted as a credential")
			}
		}

		apiStatus := func(authorization string) int {
			req := httptest.NewRequest("POST", "/api/currentUser", nil)
			req.Header.Set("Authorization", authorization)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code == stdhttp.StatusOK {
				var current struct{ Name string }
				if err := json.Unmarshal(rec.Body.Bytes(), &current); err != nil || current.Name != user.Username {
					t.Fatal("currentUser did not return the authenticated member")
				}
			}
			return rec.Code
		}
		if apiStatus("Bearer "+clientToken) != stdhttp.StatusOK ||
			apiStatus("bearer  "+clientToken) != stdhttp.StatusOK ||
			apiStatus("Digest "+clientToken) != stdhttp.StatusUnauthorized {
			t.Fatal("unexpected RustDesk Authorization scheme handling")
		}

		_, deleted := request(t, "POST", "/api/admin/user_token/delete", fmt.Sprintf(`{"id":%d}`, ids[0]), adminToken, ip, "")
		_, unaffected := request(t, "GET", "/api/admin/user/current", "", memberToken, ip, "")
		if deleted.Code != 0 || apiStatus("Bearer "+clientToken) != stdhttp.StatusUnauthorized || unaffected.Code != 0 {
			t.Fatal("single-record revocation did not isolate the targeted session")
		}
		_, batch := request(t, "POST", "/api/admin/user_token/batchDelete", fmt.Sprintf(`{"ids":[%d]}`, ids[1]), adminToken, ip, "")
		_, revoked := request(t, "GET", "/api/admin/user/current", "", memberToken, ip, "")
		if batch.Code != 0 || revoked.Code != stdhttp.StatusForbidden {
			t.Fatal("batch revocation did not invalidate the remaining session")
		}
	})

	t.Run("command roles and session revocation", func(t *testing.T) {
		const ip = "192.0.2.1"
		memberToken := login(t, "/api/login", "member", ip)
		if decoded, err := hex.DecodeString(memberToken); err != nil || len(decoded) != 32 {
			t.Fatal("expected a hex-encoded 32-byte opaque token")
		}
		for _, route := range []struct{ method, path string }{
			{"GET", "/cmdList"}, {"POST", "/cmdCreate"}, {"POST", "/cmdDelete"}, {"POST", "/sendCmd"},
		} {
			_, res := request(t, route.method, "/api/admin/rustdesk"+route.path, "{}", memberToken, ip, "")
			if res.Code != stdhttp.StatusForbidden {
				t.Fatalf("member command %s returned code %d, want 403", route.path, res.Code)
			}
		}

		webToken := login(t, "/api/admin/login", "admin", ip)
		secondToken := login(t, "/api/admin/login", "admin", ip)
		if webToken == secondToken {
			t.Fatal("separate sessions received the same token")
		}
		_, list := request(t, "GET", "/api/admin/rustdesk/cmdList", "", webToken, ip, "")
		if list.Code != 0 {
			t.Fatalf("admin command list returned code %d", list.Code)
		}
		_, anonymous := request(t, "POST", "/api/admin/logout", "", "", ip, "")
		if anonymous.Code != stdhttp.StatusForbidden {
			t.Fatalf("unauthenticated logout returned code %d", anonymous.Code)
		}
		_, logout := request(t, "POST", "/api/admin/logout", "", webToken, ip, "")
		_, revoked := request(t, "GET", "/api/admin/user/current", "", webToken, ip, "")
		_, unaffected := request(t, "GET", "/api/admin/user/current", "", secondToken, ip, "")
		if logout.Code != 0 || revoked.Code != stdhttp.StatusForbidden || unaffected.Code != 0 {
			t.Fatalf("logout, revoked and unaffected codes = %d, %d, %d", logout.Code, revoked.Code, unaffected.Code)
		}
	})

	t.Run("captcha required at threshold and consumed once", func(t *testing.T) {
		const ip = "192.0.2.245"
		isolated := *rt
		isolated.LoginLimiter = utils.NewLoginLimiter(utils.SecurityPolicy{CaptchaThreshold: 2, BanThreshold: 10})
		isolated.LoginLimiter.RegisterProvider(loginCaptcha{})
		previous := handler
		handler = newRouter(&isolated)
		t.Cleanup(func() { handler = previous })

		_, early := request(t, "GET", "/api/admin/captcha", "", "", ip, "")
		if early.Code != 101 {
			t.Fatalf("captcha before threshold returned %d", early.Code)
		}
		for i, want := range []int{101, 110} {
			_, res := request(t, "POST", "/api/admin/login", `{"username":"member","password":"incorrect"}`, "", ip, "")
			if res.Code != want {
				t.Fatalf("attempt %d returned %d, want %d", i+1, res.Code, want)
			}
		}
		_, options := request(t, "GET", "/api/admin/login-options", "", "", ip, "")
		_, missing := request(t, "POST", "/api/admin/login", `{"username":"member","password":"test-password"}`, "", ip, "")
		_, challenge := request(t, "GET", "/api/admin/captcha", "", "", ip, "")
		if !options.Data.NeedCaptcha || missing.Code != 101 || challenge.Code != 0 || challenge.Data.Captcha.ID != "challenge" || challenge.Data.Captcha.B64 == "" {
			t.Fatalf("captcha required %t, login code %d, challenge code %d", options.Data.NeedCaptcha, missing.Code, challenge.Code)
		}
		const body = `{"username":"member","password":"test-password","captcha_id":"challenge","captcha":"abcd"}`
		_, success := request(t, "POST", "/api/admin/login", body, "", ip, "")
		_, replay := request(t, "POST", "/api/admin/login", body, "", ip, "")
		if success.Code != 0 || success.Data.Token == "" || replay.Code != 101 || replay.Data.Token != "" {
			t.Fatalf("captcha first use and replay returned %d, %d", success.Code, replay.Code)
		}
	})

	addProvider := func(t *testing.T, name string) {
		t.Helper()
		provider := model.Oauth{Op: name, OauthType: model.OauthTypeOidc}
		if err := db.Create(&provider).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Delete(&provider).Error; err != nil {
				t.Error(err)
			}
		})
	}
	t.Run("client login options use a single common OIDC list", func(t *testing.T) {
		before := rt.Config.App.WebSso
		t.Cleanup(func() { rt.Config.App.WebSso = before })
		check := func(sso bool, want string) {
			t.Helper()
			rt.Config.App.WebSso = sso
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", "/api/login-options", nil))
			var options []string
			if err := json.Unmarshal(rec.Body.Bytes(), &options); err != nil || rec.Code != stdhttp.StatusOK ||
				len(options) != 1 || options[0] != "common-oidc/"+want {
				t.Fatalf("web SSO %t: unexpected client options %q (HTTP %d)", sso, options, rec.Code)
			}
		}
		check(false, "[]")
		check(true, `[{"name":"webauth"}]`)
		addProvider(t, "company")
		check(false, `[{"name":"company"}]`)
		check(true, `[{"name":"company"},{"name":"webauth"}]`)
	})

	t.Run("auto OIDC needs disabled passwords and exactly one provider", func(t *testing.T) {
		settings := rt.Config.App
		t.Cleanup(func() { rt.Config.App = settings })
		rt.Config.App.Register = true
		check := func(disabled, auto bool) {
			t.Helper()
			rt.Config.App.DisablePwdLogin = disabled
			_, res := request(t, "GET", "/api/admin/login-options", "", "", "192.0.2.244", "")
			if res.Code != 0 || res.Data.DisablePwd != disabled || res.Data.Register == disabled || res.Data.AutoOIDC != auto {
				t.Fatalf("login options returned code %d, disabled %t, register %t, auto %t", res.Code, res.Data.DisablePwd, res.Data.Register, res.Data.AutoOIDC)
			}
		}
		check(true, false)
		addProvider(t, "first")
		check(false, false)
		check(true, true)
		addProvider(t, "second")
		check(true, false)
	})

	t.Run("expired sessions are rejected by both clients", func(t *testing.T) {
		const ip = "192.0.2.243"
		token := login(t, "/api/login", "member", ip)
		auth, err := rt.Services.UserService.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Model(auth.Session).Update("expired_at", time.Now().Add(-time.Minute).Unix()).Error; err != nil {
			t.Fatal(err)
		}
		status, web := request(t, "GET", "/api/admin/user/current", "", token, ip, "")
		req := httptest.NewRequest("POST", "/api/currentUser", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if status != stdhttp.StatusOK || web.Code != stdhttp.StatusForbidden || rec.Code != stdhttp.StatusUnauthorized {
			t.Fatalf("expired session returned admin HTTP %d code %d and client HTTP %d", status, web.Code, rec.Code)
		}
	})

	t.Run("invalid JSON and validation failures count once across both clients", func(t *testing.T) {
		const ip = "192.0.2.247"
		for i := 1; i <= rt.Config.App.BanThreshold; i++ {
			path, body := "/api/admin/login", "{"
			if i%2 == 0 {
				path, body = "/api/login", "{}"
			}
			_, res := request(t, "POST", path, body, "", ip, "")
			if res.Code != 101 && res.Error == "" {
				t.Fatalf("attempt %d succeeded", i)
			}
			banned, _ := rt.LoginLimiter.CheckSecurityStatus(ip)
			if banned != (i == rt.Config.App.BanThreshold) {
				t.Fatalf("ban status on failure %d = %v", i, banned)
			}
		}
	})
	t.Run("shared password failure budget ignores spoofed proxy headers", func(t *testing.T) {
		const ip = "192.0.2.2"
		var token string
		for i := 0; i < rt.Config.App.BanThreshold; i++ {
			if i == 2 {
				token = login(t, "/api/admin/login", "member", ip)
			}
			path := "/api/login"
			if i < 2 {
				path = "/api/admin/login"
			}
			_, res := request(t, "POST", path, `{"username":"member","password":"incorrect"}`, "", ip,
				fmt.Sprintf("198.51.100.%d", i+1))
			if res.Error == "" && res.Code != 101 {
				t.Fatalf("wrong password unexpectedly returned code %d", res.Code)
			}
		}
		const correctPassword = `{"username":"member","password":"test-password"}`
		_, web := request(t, "POST", "/api/admin/login", correctPassword, "", ip, "198.51.100.50")
		status, client := request(t, "POST", "/api/login", correctPassword, "", ip, "198.51.100.51")
		if web.Code != stdhttp.StatusLocked || status != stdhttp.StatusBadRequest || client.Error == "" {
			t.Fatalf("banned login returned web code %d and client HTTP %d", web.Code, status)
		}
		_, logout := request(t, "POST", "/api/admin/logout", "", token, ip, "")
		if logout.Code != 0 {
			t.Fatalf("login ban blocked an existing session from logging out, code %d", logout.Code)
		}
		login(t, "/api/login", "member", "192.0.2.3")
	})

	t.Run("optional auth never renews and protected requests reject disabled users", func(t *testing.T) {
		const ip = "192.0.2.250"
		token := login(t, "/api/login", "member", ip)
		users := rt.Services.UserService
		auth, err := users.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatal(err)
		}
		expires := time.Now().Add(time.Minute).Unix()
		if err := db.Model(auth.Session).Update("expired_at", expires).Error; err != nil {
			t.Fatal(err)
		}
		check := func(wantRefresh bool) {
			t.Helper()
			current, err := users.Authenticate(context.Background(), token)
			if err != nil {
				t.Fatal(err)
			}
			if (current.Session.ExpiredAt > expires) != wantRefresh {
				t.Fatalf("expected refresh %t, got expiry %d", wantRefresh, current.Session.ExpiredAt)
			}
		}
		request(t, "GET", "/api/admin/config/admin", "", token, ip, "")
		check(false)
		request(t, "GET", "/api/admin/user/current", "", token, ip, "")
		check(true)
		if err := db.Model(&model.User{}).Where("id = ?", user.Id).Update("status", model.COMMON_STATUS_DISABLED).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Model(&model.User{}).Where("id = ?", user.Id).Update("status", model.COMMON_STATUS_ENABLE).Error; err != nil {
				t.Error(err)
			}
		})
		for path, method := range map[string]string{"/api/admin/user/current": "GET", "/api/currentUser": "POST"} {
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("api-token", token)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != 401 {
				t.Errorf("disabled user %s returned HTTP %d", path, rec.Code)
			}
		}
	})
	t.Run("short opaque tokens cannot authorize or renew", func(t *testing.T) {
		token := strings.Repeat("a", 32)
		sum := sha256.Sum256([]byte(token))
		legacy := model.UserToken{UserId: user.Id, TokenDigest: hex.EncodeToString(sum[:]),
			ExpiredAt: time.Now().Add(time.Minute).Unix()}
		if err := db.Create(&legacy).Error; err != nil {
			t.Fatal(err)
		}
		_, res := request(t, "GET", "/api/admin/user/current", "", token, "192.0.2.4", "")
		var stored model.UserToken
		if err := db.First(&stored, legacy.Id).Error; err != nil {
			t.Fatal(err)
		}
		if res.Code != stdhttp.StatusForbidden || stored.ExpiredAt != legacy.ExpiredAt {
			t.Fatal("short token accepted or renewed")
		}

	})

	t.Run("JWT sessions have independent revocation", func(t *testing.T) {
		previousJWT := *signer
		*signer = *jwt.NewJwt("test-key", time.Hour)
		t.Cleanup(func() { *signer = previousJWT })

		const ip = "192.0.2.5"
		webToken := login(t, "/api/admin/login", "admin", ip)
		clientToken := login(t, "/api/login", "admin", ip)
		if webToken == clientToken {
			t.Fatal("two logins of the same account received the same JWT")
		}
		if userID, err := signer.ParseToken(clientToken); err != nil || userID != admin.Id {
			t.Fatalf("client token has user %d, error %v", userID, err)
		}
		auth, err := rt.Services.UserService.Authenticate(context.Background(), clientToken)
		if err != nil {
			t.Fatal(err)
		}
		stored := auth.Session
		if stored.JWTProof == "" || stored.JWTExpiresAt != stored.ExpiredAt {
			t.Fatal("JWT session was not bounded by its signed expiry")
		}
		_, logout := request(t, "POST", "/api/admin/logout", "", webToken, ip, "")
		_, revoked := request(t, "GET", "/api/admin/user/current", "", webToken, ip, "")
		_, active := request(t, "GET", "/api/admin/user/current", "", clientToken, ip, "")
		if logout.Code != 0 || revoked.Code != stdhttp.StatusForbidden || active.Code != 0 {
			t.Fatalf("logout, revoked and active JWT codes = %d, %d, %d", logout.Code, revoked.Code, active.Code)
		}
		*signer = *jwt.NewJwt("replacement-test-key", time.Hour)
		_, rotated := request(t, "GET", "/api/admin/user/current", "", clientToken, ip, "")
		if rotated.Code != stdhttp.StatusForbidden {
			t.Fatal("previous signing key still authorized the session")
		}
	})
	t.Run("additional security boundaries", func(t *testing.T) {
		testSecurityReview(t, rt, db, handler, admin, user)
	})
	t.Run("web login and guest shares", func(t *testing.T) {
		testWebClient(t, db, handler, user.Id)
	})
	t.Run("address book protocol", func(t *testing.T) { testBookHTTP(t, rt, db, handler); testAdminBookScopes(t, rt, db, handler) })
	t.Run("reporting retries and device identity", func(t *testing.T) {
		testReportingRoutes(t, rt, db, handler)
	})
}
