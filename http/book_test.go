package http

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

func testBookHTTP(t *testing.T, rt *app.Runtime, db *gorm.DB, handler http.Handler) {
	if err := db.AutoMigrate(&model.AddressBookCollection{}, &model.AddressBook{}, &model.Tag{}, &model.AddressBookCollectionRule{}, &model.ShareRecord{}); err != nil {
		t.Fatal(err)
	}
	user := &model.User{Username: "book-user", GroupId: 7}
	if err := db.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	token := rt.Services.UserService.Issue(context.Background(), user, &model.LoginLog{UserId: user.Id})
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
	row := rt.Services.AddressBookService.InfoByUserIdAndIdAndCid(user.Id, "dev", 0)
	if row.RowId == 0 || row.Password != "unchanged" || row.Alias != "" || row.Hash != "" || row.Hostname != "" || string(row.Tags) != "[]" || !row.ForceAlwaysRelay {
		t.Fatal("patch changed omitted or protected fields")
	}
	send("PUT", "peer/update/"+guid, `{"id":"dev","tags":null}`, 200)
	if got := rt.Services.AddressBookService.InfoByUserIdAndIdAndCid(user.Id, "dev", 0); string(got.Tags) != "null" {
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

func testAdminBookScopes(t *testing.T, rt *app.Runtime, db *gorm.DB, handler http.Handler) {
	yes := true
	staff := &model.User{Username: "book-admin", GroupId: 8, IsAdmin: &yes}
	if err := db.Create(staff).Error; err != nil {
		t.Fatal(err)
	}
	member := &model.User{Username: "book-member", GroupId: 8}
	if err := db.Create(member).Error; err != nil {
		t.Fatal(err)
	}
	authenticate := func(user *model.User) string {
		session := rt.Services.UserService.Issue(context.Background(), user, &model.LoginLog{UserId: user.Id})
		if session == nil {
			t.Fatal("missing session")
		}
		return session.Token
	}
	adminToken, userToken := authenticate(staff), authenticate(member)
	request := func(method, path, token, body string, want int) int {
		t.Helper()
		req := httptest.NewRequest(method, "/api/admin/"+path, strings.NewReader(body))
		req.Header.Set("api-token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var res struct {
			Code int
			Data struct{ Total int }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res.Code != want {
			t.Fatalf("%s returned %d, want %d (%v)", path, res.Code, want, err)
		}
		return res.Data.Total
	}
	request("GET", "my/address_book/list", "", "", 403)
	request("GET", "address_book/list", userToken, "", 403)
	request("POST", "my/address_book/create", userToken, fmt.Sprintf("{\"id\":\"personal\",\"user_id\":%d}", staff.Id), 0)
	filter := fmt.Sprintf("?user_id=%d", member.Id)
	if request("GET", "my/address_book/list"+filter, adminToken, "", 0) != 0 {
		t.Fatal("admin personal route escaped owner scope")
	}
	if request("GET", "address_book/list"+filter, adminToken, "", 0) != 1 {
		t.Fatal("admin filter")
	}
	if request("GET", "my/address_book/list", userToken, "", 0) != 1 {
		t.Fatal("personal filter")
	}
	row := rt.Services.AddressBookService.InfoByUserIdAndIdAndCid(member.Id, "personal", 0)
	body := fmt.Sprintf("{\"row_id\":%d}", row.RowId)
	request("POST", "my/address_book/delete", adminToken, body, 101)
	request("POST", "address_book/delete", adminToken, body, 0)
}
