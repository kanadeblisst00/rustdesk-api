package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	stdhttp "net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"gorm.io/gorm"
)

func testSecurityReview(t *testing.T, rt *app.Runtime, db *gorm.DB, router *gin.Engine, admin, member model.User) {
	t.Helper()
	adminToken := rt.Services.UserService.Issue(context.Background(), &admin, &model.LoginLog{UserId: admin.Id}).Token
	memberToken := rt.Services.UserService.Issue(context.Background(), &member, &model.LoginLog{UserId: member.Id}).Token

	call := func(method, path, body, token, ip, forwarded string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = net.JoinHostPort(ip, "12345")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("api-token", token)
		req.Header.Set("X-Forwarded-For", forwarded)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	type response struct {
		Code        int
		AccessToken string `json:"access_token"`
		Data        map[string]any
	}
	decode := func(t *testing.T, rec *httptest.ResponseRecorder) response {
		t.Helper()
		var res response
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("invalid response: status %d, body %s", rec.Code, rec.Body.String())
		}
		return res
	}

	t.Run("OAuth codes are scoped and only redeemable once", func(t *testing.T) {
		const ip = "192.0.2.20"
		const identity = "&id=device-a&uuid=uuid-a"
		oauth := rt.Services.OauthService
		oauth.SetOauthCache("bind-code", &service.OauthCacheItem{
			Action: service.OauthActionTypeBind, Op: "github", UserId: admin.Id,
		}, 300)
		t.Cleanup(func() { oauth.DeleteOauthCache("bind-code") })
		for _, path := range []string{"/api/oidc/auth-query", "/api/admin/oidc/auth-query"} {
			if rec := call("GET", path+"?code=bind-code", "", "", ip, ""); rec.Code != stdhttp.StatusBadRequest {
				t.Fatalf("bind code accepted by %s: HTTP %d", path, rec.Code)
			}
		}
		if res := decode(t, call("POST", "/api/admin/oauth/confirm", `{"code":"bind-code"}`, memberToken, ip, "")); res.Code != 403 {
			t.Fatalf("web confirmation accepted binding code: %d", res.Code)
		}

		if rec := call("POST", "/api/oidc/auth", "null", "", ip, ""); rec.Code != stdhttp.StatusBadRequest {
			t.Fatalf("null OAuth request returned HTTP %d", rec.Code)
		}

		start := call("POST", "/api/oidc/auth", `{"op":"webauth","id":"device-a","uuid":"uuid-a"}`, "", ip, "")
		var started struct{ Code string }
		if err := json.Unmarshal(start.Body.Bytes(), &started); err != nil || len(started.Code) != 64 {
			t.Fatalf("web authorization did not return a 64-character code: HTTP %d", start.Code)
		}
		codeQuery := "?code=" + url.QueryEscape(started.Code)
		pending := call("GET", "/api/oidc/auth-query"+codeQuery+identity, "", "", ip, "")
		var wait map[string]string
		if err := json.Unmarshal(pending.Body.Bytes(), &wait); err != nil || pending.Code != stdhttp.StatusOK ||
			pending.Header().Get("Cache-Control") != "no-store" || wait["error"] != "No authed oidc is found" ||
			wait["message"] == "" || wait["access_token"] != "" {
			t.Fatal("unexpected OIDC response while waiting for web confirmation")
		}
		confirmBody := fmt.Sprintf(`{"code":%q}`, started.Code)
		if res := decode(t, call("POST", "/api/admin/oauth/confirm", confirmBody, memberToken, ip, "")); res.Code != 0 {
			t.Fatalf("web confirmation failed: %d", res.Code)
		}
		if res := decode(t, call("POST", "/api/admin/oauth/confirm", confirmBody, adminToken, ip, "")); res.Code != 403 {
			t.Fatalf("second confirmation overwrote the account: %d", res.Code)
		}
		for _, path := range []string{
			"/api/admin/oidc/auth-query" + codeQuery,
			"/api/oidc/auth-query" + codeQuery + "&id=device-a&uuid=wrong",
		} {
			if rec := call("GET", path, "", "", ip, ""); rec.Code != stdhttp.StatusBadRequest {
				t.Fatalf("wrong channel or device accepted: HTTP %d", rec.Code)
			}
		}

		results := make(chan *httptest.ResponseRecorder, 2)
		for i := 0; i < 2; i++ {
			go func() { results <- call("GET", "/api/oidc/auth-query"+codeQuery+identity, "", "", ip, "") }()
		}
		granted := 0
		for i := 0; i < 2; i++ {
			rec := <-results
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("OAuth response is cacheable")
			}
			res := decode(t, rec)
			if res.AccessToken != "" {
				granted++
				auth, err := rt.Services.UserService.Authenticate(context.Background(), res.AccessToken)
				if err != nil || auth.User.Id != member.Id {
					t.Fatal("issued token belongs to the wrong user")
				}
			}
		}
		if granted != 1 {
			t.Fatalf("concurrent redemption issued %d tokens", granted)
		}

		oauth.SetOauthCache("web-admin-code", &service.OauthCacheItem{
			Action: service.OauthActionTypeLogin, Op: "github", UserId: admin.Id, WebAdmin: true,
		}, 300)
		if rec := call("GET", "/api/oidc/auth-query?code=web-admin-code", "", "", ip, ""); rec.Code != stdhttp.StatusBadRequest {
			t.Fatalf("desktop polling accepted a web-admin code: HTTP %d", rec.Code)
		}
		res := decode(t, call("GET", "/api/admin/oidc/auth-query?code=web-admin-code", "", "", ip, ""))
		if res.Code != 0 || res.Data["token"] == nil {
			t.Fatalf("web-admin polling returned code %d", res.Code)
		}
		if err := db.Model(&member).Update("status", model.COMMON_STATUS_DISABLED).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Model(&member).Update("status", model.COMMON_STATUS_ENABLE).Error })
		oauth.SetOauthCache("disabled-user-code", &service.OauthCacheItem{
			Action: service.OauthActionTypeLogin, Op: "github", UserId: member.Id,
		}, 300)
		if rec := call("GET", "/api/oidc/auth-query?code=disabled-user-code", "", "", ip, ""); rec.Code != stdhttp.StatusBadRequest {
			t.Fatalf("disabled user obtained a session: HTTP %d", rec.Code)
		}
	})

	t.Run("same OAuth email requires explicit binding", func(t *testing.T) {
		if err := db.Model(&admin).Update("email", "Admin@example.test").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.Oauth{Op: "github", OauthType: model.OauthTypeGithub}).Error; err != nil {
			t.Fatal(err)
		}
		identity := &model.OauthUser{OpenId: "provider-user", Username: "new-user", Email: "admin@example.test"}
		users := rt.Services.UserService
		if err, user := users.RegisterByOauth(identity, "github"); !errors.Is(err, service.ErrOauthAccountLinkRequired) || user != nil {
			t.Fatalf("same-email registration returned user=%v, err=%v", user != nil, err)
		}
		if user := users.InfoByOauthId("github", identity.OpenId); user != nil {
			t.Fatal("same-email OAuth identity was bound automatically")
		}

		oauth := rt.Services.OauthService
		oauth.SetOauthCache("verified-identity", &service.OauthCacheItem{
			Action: service.OauthActionTypeLogin, Op: "github", OpenId: identity.OpenId,
			Verifier: "server-only-verifier", Nonce: "server-only-nonce",
		}, 300)
		const ip = "192.0.2.21"
		info := call("GET", "/api/admin/oauth/info?code=verified-identity", "", adminToken, ip, "")
		if res := decode(t, info); res.Code != 0 || strings.Contains(info.Body.String(), "server-only") {
			t.Fatal("pending binding info is unavailable or exposes provider proof")
		}
		bind := func(token string) response {
			return decode(t, call("POST", "/api/admin/oauth/bindConfirm", `{"code":"verified-identity"}`, token, ip, ""))
		}
		if res := bind(adminToken); res.Code != 0 {
			t.Fatalf("explicit binding failed: %d", res.Code)
		}
		if res := bind(memberToken); res.Code != 403 {
			t.Fatalf("binding replay returned %d", res.Code)
		}
		if user := users.InfoByOauthId("github", identity.OpenId); user == nil || user.Id != admin.Id {
			t.Fatal("OAuth binding did not persist for the confirming account")
		}
		oauth.DeleteOauthCache("verified-identity")

		identity = &model.OauthUser{OpenId: "fresh-provider-user", Username: "new-user", Email: "new@example.test"}
		if err, user := users.RegisterByOauth(identity, "github"); err != nil || user == nil || user.Id == 0 {
			t.Fatalf("new OAuth account registration failed: %v", err)
		}
	})

	t.Run("sharing directory limits group visibility and fields", func(t *testing.T) {
		group := model.Group{IdModel: model.IdModel{Id: 10}, Name: "member-group"}
		other := model.Group{IdModel: model.IdModel{Id: 11}, Name: "admin-group"}
		if err := db.Create(&[]*model.Group{&group, &other}).Error; err != nil {
			t.Fatal(err)
		}
		for userID, groupID := range map[uint]uint{member.Id: group.Id, admin.Id: other.Id} {
			if err := db.Model(&model.User{}).Where("id = ?", userID).Updates(map[string]any{
				"group_id": groupID, "email": "hidden@example.test", "remark": "private-note",
			}).Error; err != nil {
				t.Fatal(err)
			}
		}
		list := func(token string) response {
			rec := call("POST", "/api/admin/user/groupUsers", "", token, "192.0.2.22", "")
			if strings.Contains(rec.Body.String(), "hidden@example.test") || strings.Contains(rec.Body.String(), "private-note") {
				t.Fatal("sharing directory leaked private fields")
			}
			return decode(t, rec)
		}
		memberList, adminList := list(memberToken), list(adminToken)
		users, ok := memberList.Data["users"].([]any)
		if !ok || len(users) != 1 || users[0].(map[string]any)["id"] != float64(member.Id) {
			t.Fatal("ordinary account can see users outside its group")
		}
		if groups := memberList.Data["groups"].([]any); len(groups) != 1 {
			t.Fatal("ordinary account can see other groups")
		}
		if groups := adminList.Data["groups"].([]any); len(groups) != 2 {
			t.Fatal("administrator cannot see both groups")
		}
	})

	t.Run("audit source limits and acknowledgements", func(t *testing.T) {
		const body = `{"action":"new","id":"peer","uuid":"device-uuid","conn_id":42,"session_id":9007199254740993}`
		if rec := call("POST", "/api/audit/conn", body, "", "198.51.100.7", "192.0.2.7"); rec.Code != stdhttp.StatusForbidden {
			t.Fatalf("spoofed audit source returned HTTP %d", rec.Code)
		}
		if rec := call("POST", "/api/audit/conn", body, "", "192.0.2.7", ""); rec.Code != stdhttp.StatusOK || rec.Body.Len() != 0 {
			t.Fatalf("successful audit returned HTTP %d or a nonempty body", rec.Code)
		}
		closeReport := func(uuid string) {
			rec := call("POST", "/api/audit/conn",
				fmt.Sprintf(`{"action":"close","id":"peer","uuid":%q,"conn_id":42}`, uuid), "", "192.0.2.7", "")
			if rec.Code != stdhttp.StatusOK {
				t.Fatalf("close audit returned HTTP %d", rec.Code)
			}
		}
		closeReport("another-uuid")
		var row model.AuditConn
		if err := db.Where("peer_id = ?", "peer").First(&row).Error; err != nil || row.CloseTime != 0 || row.SessionId != "9007199254740993" {
			t.Fatalf("wrong UUID or precision loss changed the audit record: %v", err)
		}
		closeReport("device-uuid")
		if err := db.First(&row, row.Id).Error; err != nil || row.CloseTime == 0 {
			t.Fatalf("expected the matching audit to be closed: %v", err)
		}
		if rec := call("POST", "/api/audit/file", strings.Repeat(" ", 257*1024), "", "192.0.2.7", ""); rec.Code != stdhttp.StatusRequestEntityTooLarge {
			t.Fatalf("oversized audit returned HTTP %d", rec.Code)
		}
		if rec := call("POST", "/api/audit/file", `{"id":"peer","info":"{}"}`, "", "2001:db8::5", ""); rec.Code != stdhttp.StatusOK || rec.Body.Len() != 0 {
			t.Fatalf("configured IPv6 audit source returned HTTP %d or a nonempty body", rec.Code)
		}
		if err := db.Exec("CREATE TRIGGER reject_audit_file BEFORE INSERT ON audit_files BEGIN SELECT RAISE(ABORT, 'test insert failure'); END").Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Exec("DROP TRIGGER reject_audit_file").Error })
		if rec := call("POST", "/api/audit/file", `{"id":"peer","info":"{}"}`, "", "192.0.2.7", ""); rec.Code != stdhttp.StatusInternalServerError {
			t.Fatalf("audit storage failure returned HTTP %d", rec.Code)
		}
		if rec := call("POST", "/api/shared-peer", `{"share_token":42}`, "", "192.0.2.7", ""); rec.Code != stdhttp.StatusOK || decode(t, rec).Code != 101 {
			t.Fatal("malformed share token did not return a validation error")
		}
	})
}
