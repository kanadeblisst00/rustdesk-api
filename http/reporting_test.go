package http

import (
	"context"
	"encoding/json"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"gorm.io/gorm"
)

func testReportingRoutes(t *testing.T, db *gorm.DB, handler *gin.Engine) {
	t.Helper()
	postWithToken := func(path, body, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.52:8000"
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	post := func(path, body string) *httptest.ResponseRecorder {
		return postWithToken(path, body, "")
	}
	t.Run("audit retry cannot close a later connection", func(t *testing.T) {
		const first = `{"id":"retry-peer","uuid":"audit-uuid","conn_id":20,"action":"new","nonce":"open-1"}`
		const closeFirst = `{"id":"retry-peer","uuid":"audit-uuid","conn_id":20,"action":"close","nonce":"close-1"}`
		const second = `{"id":"retry-peer","uuid":"audit-uuid","conn_id":20,"action":"new","nonce":"open-2"}`
		for _, body := range []string{first, first, closeFirst, second, closeFirst} {
			if rec := post("/api/audit/conn", body); rec.Code != stdhttp.StatusOK || rec.Body.Len() != 0 {
				t.Fatalf("audit returned HTTP %d or a nonempty response", rec.Code)
			}
		}
		var entries []model.AuditConn
		if err := db.Where("peer_id = ?", "retry-peer").Order("id").Find(&entries).Error; err != nil {
			t.Fatal(err)
		}
		if len(entries) != 2 || entries[0].CloseTime == 0 || entries[1].CloseTime != 0 {
			t.Fatalf("retry changed connection history: %+v", entries)
		}
		changed := strings.Replace(first, `"conn_id":20`, `"conn_id":21`, 1)
		if rec := post("/api/audit/conn", changed); rec.Code != stdhttp.StatusConflict {
			t.Fatalf("nonce conflict returned HTTP %d", rec.Code)
		}
		if rec := post("/api/audit/file", `{"id":"retry-peer","uuid":"audit-uuid","nonce":"open-1"}`); rec.Code != stdhttp.StatusOK {
			t.Fatalf("separate audit type returned HTTP %d", rec.Code)
		}
	})
	t.Run("device reports cannot overwrite another UUID", func(t *testing.T) {
		peer := &model.Peer{Id: "existing-device", Uuid: "expected-uuid", Hostname: "before"}
		legacy := &model.Peer{Id: "legacy-device"}
		if err := db.Create(&[]*model.Peer{peer, legacy}).Error; err != nil {
			t.Fatal(err)
		}
		if rec := post("/api/sysinfo", `{"id":"existing-device","uuid":"different-uuid","hostname":"forged"}`); rec.Code != stdhttp.StatusConflict {
			t.Fatalf("mismatched UUID returned HTTP %d", rec.Code)
		}
		if rec := post("/api/heartbeat", `{"id":"existing-device","uuid":"different-uuid"}`); rec.Code != stdhttp.StatusOK {
			t.Fatalf("heartbeat protocol changed to HTTP %d", rec.Code)
		}
		if err := db.First(peer, peer.RowId).Error; err != nil {
			t.Fatal(err)
		}
		if peer.Uuid != "expected-uuid" || peer.Hostname != "before" || peer.LastOnlineTime != 0 {
			t.Fatalf("mismatched report changed device: %+v", peer)
		}
		if rec := post("/api/sysinfo", `{"id":"existing-device","uuid":"expected-uuid","hostname":"after"}`); rec.Code != stdhttp.StatusOK || rec.Body.String() != "SYSINFO_UPDATED" {
			t.Fatalf("valid report returned HTTP %d or the wrong acknowledgement", rec.Code)
		}
		post("/api/heartbeat", `{"id":"existing-device","uuid":"expected-uuid"}`)
		if err := db.First(peer, peer.RowId).Error; err != nil {
			t.Fatal(err)
		}
		if peer.Hostname != "after" || peer.LastOnlineTime == 0 || peer.LastOnlineIp != "192.0.2.52" {
			t.Fatalf("valid device reports did not update state: %+v", peer)
		}
		if rec := post("/api/sysinfo", `{"id":"legacy-device","uuid":"first-uuid"}`); rec.Code != stdhttp.StatusOK {
			t.Fatalf("legacy enrollment returned HTTP %d", rec.Code)
		}
		if err := db.First(legacy, legacy.RowId).Error; err != nil || legacy.Uuid != "first-uuid" {
			t.Fatalf("legacy device was not enrolled: %v", err)
		}
	})
	t.Run("client logout rolls back if device release fails", func(t *testing.T) {
		peer := &model.Peer{Id: "logout-device", Uuid: "logout-uuid"}
		if err := db.Create(peer).Error; err != nil {
			t.Fatal(err)
		}
		rec := post("/api/login", `{"username":"member","password":"test-password","id":"logout-device","uuid":"logout-uuid"}`)
		var login struct {
			AccessToken string `json:"access_token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil || login.AccessToken == "" {
			t.Fatalf("could not log in device, HTTP %d, error %v", rec.Code, err)
		}
		if err := db.Exec("CREATE TRIGGER reject_owner_clear BEFORE UPDATE OF session_bound ON peers WHEN NEW.session_bound = 0 BEGIN SELECT RAISE(ABORT, 'simulated device release failure'); END").Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Exec("DROP TRIGGER IF EXISTS reject_owner_clear").Error })
		if rec := postWithToken("/api/logout", "", login.AccessToken); rec.Code != stdhttp.StatusInternalServerError {
			t.Fatalf("logout returned HTTP %d after rollback", rec.Code)
		}
		if _, err := service.AllService.UserService.Authenticate(context.Background(), login.AccessToken); err != nil {
			t.Fatal("logout removed the session despite rollback")
		}
		if err := db.Exec("DROP TRIGGER reject_owner_clear").Error; err != nil {
			t.Fatal(err)
		}
		if rec := postWithToken("/api/logout", "", login.AccessToken); rec.Code != stdhttp.StatusOK {
			t.Fatalf("logout retry returned HTTP %d", rec.Code)
		}
		if err := db.First(peer, peer.RowId).Error; err != nil || peer.UserId != 0 || peer.SessionBound {
			t.Fatalf("logout retry did not release ownership: %+v, %v", peer, err)
		}
	})
	t.Run("registration respects password login policy and confirmation", func(t *testing.T) {
		previous := global.Config.App
		t.Cleanup(func() { global.Config.App = previous })
		global.Config.App.Register = true
		global.Config.App.RegisterStatus = int(model.COMMON_STATUS_ENABLE)
		global.Config.App.DisablePwdLogin = true

		const route = "/api/admin/user/register"
		const form = `{"username":"new-registrant","password":"new-password","confirm_password":"new-password"}`
		type result struct {
			Code int
			Data struct {
				Token    string
				Register bool
			}
		}
		decode := func(rec *httptest.ResponseRecorder) result {
			t.Helper()
			var res result
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatalf("registration returned HTTP %d and invalid JSON: %v", rec.Code, err)
			}
			return res
		}
		options := httptest.NewRecorder()
		handler.ServeHTTP(options, httptest.NewRequest("GET", "/api/admin/login-options", nil))
		if res := decode(options); res.Code != 0 || res.Data.Register {
			t.Fatal("registration advertised during password login disablement")
		}
		if res := decode(post(route, form)); res.Code == 0 || res.Data.Token != "" {
			t.Fatal("registration bypassed password login disablement")
		}
		global.Config.App.DisablePwdLogin = false
		const mismatch = `{"username":"new-registrant","password":"new-password","confirm_password":"other-password"}`
		if res := decode(post(route, mismatch)); res.Code == 0 || res.Data.Token != "" {
			t.Fatal("registration accepted a mismatched password confirmation")
		}
		var count int64
		if err := db.Model(&model.User{}).Where("username = ?", "new-registrant").Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("rejected registrations created an account: %d, %v", count, err)
		}
		if res := decode(post(route, form)); res.Code != 0 || res.Data.Token == "" {
			t.Fatal("valid registration did not issue its normal login token")
		}
	})
}
