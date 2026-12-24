package http

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"gorm.io/gorm"
)

func testBookHTTP(t *testing.T, db *gorm.DB, handler http.Handler) {
	if err := db.AutoMigrate(&model.AddressBookCollection{}, &model.AddressBook{}, &model.Tag{}, &model.AddressBookCollectionRule{}, &model.ShareRecord{}); err != nil {
		t.Fatal(err)
	}
	user := &model.User{Username: "book-user", GroupId: 7}
	if err := db.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	token := service.AllService.UserService.Login(user, &model.LoginLog{UserId: user.Id})
	if token == nil {
		t.Fatal("book session")
	}
	guid := fmt.Sprintf("7-%d-0", user.Id)
	send := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/ab/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token.Token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s returned %d, want %d (%s)", method, path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	send("POST", "peer/add/"+guid, `{"id":"dev","password":"unchanged","alias":"before","hash":"old","tags":["x"],"forceAlwaysRelay":"true"}`, 200)
	for _, body := range []string{`{}`, `{"id":1}`, `{"id":""}`, `{"id":null}`, `{"id":"dev","alias":null}`} {
		send("PUT", "peer/update/"+guid, body, 400)
	}
	send("PUT", "peer/update/"+guid, `{"id":"dev","alias":"","hash":"","tags":[],"user_id":222,"collection_id":555,"hostname":"ignored"}`, 200)
	row := service.AllService.AddressBookService.InfoByUserIdAndIdAndCid(user.Id, "dev", 0)
	if row.RowId == 0 || row.Password != "unchanged" || row.Alias != "" || row.Hash != "" || row.Hostname != "" || string(row.Tags) != "[]" || !row.ForceAlwaysRelay {
		t.Fatal("patch changed omitted or protected fields")
	}
	send("PUT", "peer/update/"+guid, `{"id":"dev","tags":null}`, 200)
	if got := service.AllService.AddressBookService.InfoByUserIdAndIdAndCid(user.Id, "dev", 0); string(got.Tags) != "null" {
		t.Fatal("explicit null tags lost")
	}
	send("POST", "peers?ab="+guid+"-extra", "", 400)
	if data := send("POST", "peers?ab="+strings.TrimSuffix(guid, "-0"), "", 200); !strings.Contains(data, `"total":1`) || !strings.Contains(data, `"licensed_devices":99999`) {
		t.Fatal("personal list shape")
	}
	send("POST", "tag/add/"+guid, `{"name":"before","color":12}`, 200)
	send("PUT", "tag/rename/"+guid, `{"old":"before","new":"after"}`, 200)
	send("PUT", "tag/update/"+guid, `{"name":"after","color":0}`, 200)
	if data := send("POST", "tags/"+guid, "", 200); !strings.Contains(data, `"color":0`) {
		t.Fatal("zero color lost")
	}
	send("DELETE", "tag/"+guid, `["after"]`, 200)
	send("DELETE", "peer/"+guid, `["dev"]`, 200)
}
