package http

import (
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func testReportingRoutes(t *testing.T, db *gorm.DB, handler *gin.Engine) {
	t.Helper()
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.52:8000"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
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
}
