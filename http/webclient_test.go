package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/model/custom_types"
	"gorm.io/gorm"
)

func testWebClient(t *testing.T, db *gorm.DB, handler http.Handler, userID uint) {
	if err := db.AutoMigrate(&model.AddressBook{}, &model.ShareRecord{}); err != nil {
		t.Fatal(err)
	}
	peer := model.AddressBook{UserId: userID, Id: "guest-device", Hostname: "test-host", Username: "owner", Hash: "private-hash"}
	if err := db.Create(&peer).Error; err != nil {
		t.Fatal(err)
	}
	share := model.ShareRecord{UserId: userID, PeerId: peer.Id, ShareToken: "guest-share", Password: "temporary", Expire: 60}
	if err := db.Create(&share).Error; err != nil {
		t.Fatal(err)
	}
	type result struct {
		Code        int
		Message     string
		Data        map[string]any
		AccessToken string `json:"access_token"`
	}
	post := func(path, body, token string, want int) result {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Referer", "https://example.test/webclient/")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var res result
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || rec.Code != want {
			t.Fatalf("%s: HTTP %d %v", path, rec.Code, err)
		}
		return res
	}
	login := post("login", `{"username":"member","password":"test-password","id":"browser","uuid":"web-identity"}`, "", 200)
	if login.AccessToken == "" {
		t.Fatal("missing Web session")
	}
	var record model.LoginLog
	if err := db.Where("device_id = ?", "browser").First(&record).Error; err != nil || record.Client != model.LoginLogClientWeb || record.UserId != userID || record.Uuid != "web-identity" {
		t.Fatalf("Web login record: %v", err)
	}
	for _, path := range []string{"server-config", "server-config-v2"} {
		post(path, "", "", 401)
	}
	v1 := post("server-config", "", login.AccessToken, 200).Data
	v2 := post("server-config-v2", "", login.AccessToken, 200).Data
	peers, ok := v1["peers"].(map[string]any)
	if !ok || peers[peer.Id] == nil || len(v1) != 3 || len(v2) != 2 || v2["id_server"] != v1["id_server"] || v2["key"] != v1["key"] {
		t.Fatal("inconsistent Web configuration or peer projection")
	}
	const body = `{"share_token":"guest-share"}`
	checkGuest := func() {
		guest := post("shared-peer", body, "", 200)
		item, ok := guest.Data["peer"].(map[string]any)
		if guest.Code != 0 || !ok || item["tmppwd"] != "temporary" || guest.Data["key"] != v1["key"] || guest.Data["id_server"] != v1["id_server"] {
			t.Fatal("invalid guest configuration")
		}
		info, ok := item["info"].(map[string]any)
		if !ok || info["id"] != peer.Id || info["hostname"] != peer.Hostname || info["username"] != peer.Username || info["hash"] != "" {
			t.Fatal("guest peer projection")
		}
	}
	checkGuest()
	if err := db.Model(&share).UpdateColumn("created_at", custom_types.AutoTime(time.Now().Add(-time.Hour))).Error; err != nil {
		t.Fatal(err)
	}
	if res := post("shared-peer", body, "", 200); res.Code != 101 || res.Message != "share expired" || res.Data != nil {
		t.Fatal("expired guest share accepted")
	}
	if err := db.Model(&share).UpdateColumn("expire", 0).Error; err != nil {
		t.Fatal(err)
	}
	checkGuest()
	if res := post("shared-peer", `{"share_token":"unknown"}`, "", 200); res.Code != 101 || res.Message != "share not found" {
		t.Fatal("unknown share accepted")
	}
}
