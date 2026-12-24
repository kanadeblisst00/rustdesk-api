package service

import (
	"context"
	"testing"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/model"
)

func TestPaginationAdminQueries(t *testing.T) {
	db := testdb.Open(t)
	if err := db.AutoMigrate(&model.User{}, &model.UserToken{}, &model.AuditConn{}, &model.AuditFile{}, &model.Group{}, &model.DeviceGroup{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s := New(&config.Config{}, db, nil, nil, nil)
	for i, name := range []string{"alpha", "beta", "alphabet"} {
		id := uint(i + 1)
		if err := db.Create(&model.User{Username: name, GroupId: id}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.UserToken{UserId: id, TokenDigest: "0123456789", JWTProof: "internal"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.AuditConn{PeerId: name, FromPeer: "src"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.AuditFile{PeerId: name, FromPeer: "src"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	groups, err := s.GroupService.DeviceGroupList(ctx, 0, 9999)
	if err != nil || groups.Total != 0 || groups.Page != 1 || groups.PageSize != int64(MaxPageSize) {
		t.Fatalf("empty device groups: %v", err)
	}
	group := uint(3)
	users, err := s.UserService.List(ctx, 1, 1, UserFilter{Username: "alpha", GroupID: &group})
	if err != nil || users.Total != 1 || len(users.Users) != 1 || users.Users[0].Username != "alphabet" {
		t.Fatalf("combined user filter: %v", err)
	}
	zero := uint(0)
	users, err = s.UserService.List(ctx, 1, 1, UserFilter{GroupID: &zero})
	if err != nil || users.Total != 0 {
		t.Fatalf("group zero was not restricted: %v", err)
	}
	sessions, err := s.UserService.TokenList(ctx, 1, 1, 3)
	if err != nil || sessions.Total != 1 || len(sessions.UserTokens) != 1 {
		t.Fatalf("session filter: %v", err)
	}
	token := sessions.UserTokens[0]
	if token.UserId != 3 || token.TokenDigest != "" || token.JWTProof != "" || token.TokenPreview != "0123****4567" {
		t.Fatal("unexpected session projection")
	}
	filter := AuditFilter{PeerID: "alpha", FromPeer: "sr"}
	conns, err := s.AuditService.AuditConnList(ctx, 1, 1, filter)
	if err != nil || conns.Total != 2 || len(conns.AuditConns) != 1 || conns.AuditConns[0].PeerId != "alphabet" {
		t.Fatalf("audit connection ordering: %v", err)
	}
	files, err := s.AuditService.AuditFileList(ctx, 2, 1, filter)
	if err != nil || files.Total != 2 || len(files.AuditFiles) != 1 || files.AuditFiles[0].PeerId != "alpha" {
		t.Fatalf("file ordering: %v", err)
	}
	if _, err := s.ServerCmdService.List(ctx, 1, 1); err == nil {
		t.Fatal("missing command table returned success")
	}
	if _, err := s.OauthService.List(ctx, 1, 1); err == nil {
		t.Fatal("missing provider table returned success")
	}
}
