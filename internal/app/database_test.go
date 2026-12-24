package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/internal/testdb"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/sirupsen/logrus"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/text/language"
	"gorm.io/gorm"
)

func databaseApp(t *testing.T) (*Runtime, *gorm.DB) {
	t.Helper()
	a := &Runtime{}
	a.Logger = logrus.New()
	a.Logger.SetOutput(io.Discard)
	a.Localizer = func(string) *i18n.Localizer { return i18n.NewLocalizer(i18n.NewBundle(language.English), "en") }
	db := testdb.Open(t)
	a.Services = service.New(&a.Config, db, a.Logger, jwt.NewJwt("", time.Hour), nil)
	return a, db
}

func mustDB(t *testing.T, result *gorm.DB) {
	t.Helper()
	if result.Error != nil {
		t.Fatal(result.Error)
	}
}

func countRows(t *testing.T, db *gorm.DB, m any, want int64) {
	t.Helper()
	var n int64
	mustDB(t, db.Model(m).Count(&n))
	if n != want {
		t.Fatalf("%T: got %d rows, want %d", m, n, want)
	}
}

func parallelBoot(t *testing.T, a *Runtime, db *gorm.DB) {
	t.Helper()
	start := make(chan struct{})
	results := make(chan error, 4)
	for range cap(results) {
		go func() { <-start; results <- a.InitializeDatabase(db) }()
	}
	close(start)
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestDatabaseInitialization(t *testing.T) {
	a, db := databaseApp(t)
	parallelBoot(t, a, db)

	countRows(t, db, &model.Group{}, 2)
	countRows(t, db, &model.Version{}, 1)
	countRows(t, db, &model.User{}, 1)
	var user model.User
	mustDB(t, db.First(&user))
	if user.Username != "admin" || user.IsAdmin == nil || !*user.IsAdmin || user.Password == "" || user.GroupId == 0 {
		t.Fatal("incomplete administrator")
	}
	for _, kind := range []int{model.GroupTypeDefault, model.GroupTypeShare} {
		countRows(t, db.Where("type = ?", kind), &model.Group{}, 1)
	}
	if !db.Migrator().HasIndex(&model.UserToken{}, "idx_user_tokens_device_expiry") || !db.Migrator().HasTable(&model.AuditReceipt{}) {
		t.Fatal("missing session index or audit receipts")
	}
	mustDB(t, db.Create(&model.Peer{Id: "desk", Uuid: "first", UserId: user.Id}))
	if err := db.Create(&model.Peer{Id: "desk", Uuid: "second"}).Error; err == nil {
		t.Fatal("duplicate device accepted")
	}
	mustDB(t, db.Create(&model.AuditFile{PeerId: "desk"}))
	mustDB(t, db.Model(&user).Update("email", "preserve@example.test"))
	if err := a.InitializeDatabase(db); err != nil {
		t.Fatal(err)
	}
	var stored model.User
	mustDB(t, db.First(&stored))
	if stored.Password != user.Password || stored.Email != "preserve@example.test" {
		t.Fatal("restart modified administrator")
	}
	countRows(t, db, &model.AuditFile{}, 1)
	countRows(t, db, &model.Version{}, 1)
}

func failVersionWrite(t *testing.T, db *gorm.DB) func() {
	t.Helper()
	callbacks := db.Callback().Create()
	if err := callbacks.Before("gorm:create").Register("test:fail_version", func(tx *gorm.DB) {
		if tx.Statement.Table == "versions" {
			tx.AddError(errors.New("injected version failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := callbacks.Remove("test:fail_version"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDatabaseBootstrapRollback(t *testing.T) {
	a, db := databaseApp(t)
	restore := failVersionWrite(t, db)
	if err := a.InitializeDatabase(db); err == nil || !strings.Contains(err.Error(), "injected version failure") {
		t.Fatalf("expected version failure, got %v", err)
	}
	restore()
	if tables, err := db.Migrator().GetTables(); err != nil || len(tables) != 0 {
		t.Fatalf("partial schema after failure: %v %v", tables, err)
	}
	if err := a.InitializeDatabase(db); err != nil {
		t.Fatal(err)
	}
	countRows(t, db, &model.User{}, 1)
}

func TestDatabaseRejectsUnknownBaseline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version uint
		want    string
	}{
		{"missing table", 0, "versions table"}, {"missing record", 0, "cannot read database version"}, {"old", 268, "unsupported database version"}, {"future", DatabaseVersion + 1, "unsupported database version"}, {"incomplete", 269, "missing table"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, db := databaseApp(t)

			mustDB(t, db.Exec("CREATE TABLE peers (id text, user_id integer)"))
			mustDB(t, db.Exec("INSERT INTO peers VALUES ('desk',1),('desk',2)"))
			if tc.name != "missing table" {
				if err := db.Migrator().CreateTable(&model.Version{}); err != nil {
					t.Fatal(err)
				}
				if tc.version != 0 {
					mustDB(t, db.Create(&model.Version{Version: tc.version}))
				}
			}
			if err := a.InitializeDatabase(db); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected result %v", err)
			}
			if db.Migrator().HasTable(&model.User{}) || db.Migrator().HasColumn(&model.Peer{}, "session_bound") || db.Migrator().HasIndex(&model.Peer{}, "uidx_peers_id") {
				t.Fatal("wrote unsupported schema")
			}
			if tc.name == "missing table" && db.Migrator().HasTable(&model.Version{}) {
				t.Fatal("created version history")
			}
			for _, owner := range []int{1, 2} {
				countRows(t, db.Where("user_id = ?", owner), &model.Peer{}, 1)
			}
		})
	}
}

func TestDatabaseStructure(t *testing.T) {
	for _, tc := range []struct{ ddl, want string }{
		{"ALTER TABLE user_tokens ADD COLUMN token text", "plaintext"},
		{"ALTER TABLE user_tokens DROP COLUMN jwt_proof", "jwt_proof"},
		{"ALTER TABLE user_thirds DROP COLUMN op", "user_thirds.op"},
		{"ALTER TABLE peers DROP COLUMN session_bound", "session_bound"},
		{"CREATE INDEX uidx_peers_id ON peers(id)", "uidx_peers_id"},
		{"CREATE UNIQUE INDEX uidx_peers_id ON peers(uuid)", "uidx_peers_id"},
		{"CREATE UNIQUE INDEX uidx_peers_id ON peers(id,uuid)", "uidx_peers_id"},
		{"CREATE UNIQUE INDEX uidx_peers_id ON peers(id) WHERE id <> ''", "uidx_peers_id"},
	} {
		t.Run(tc.ddl, func(t *testing.T) {
			a, db := databaseApp(t)

			if err := db.Migrator().CreateTable(databaseModels()...); err != nil {
				t.Fatal(err)
			}
			mustDB(t, db.Create(&model.Version{Version: DatabaseVersion}))
			if strings.HasPrefix(tc.ddl, "CREATE") {
				mustDB(t, db.Exec("DROP INDEX uidx_peers_id"))
			}
			mustDB(t, db.Exec(tc.ddl))
			if err := a.InitializeDatabase(db); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected result %v", err)
			}
			countRows(t, db, &model.Version{}, 1)
			countRows(t, db, &model.User{}, 0)
		})
	}
}

func database269(t *testing.T) (*Runtime, *gorm.DB) {
	t.Helper()
	a, db := databaseApp(t)
	if err := db.Migrator().CreateTable(databaseModels()...); err != nil {
		t.Fatal(err)
	}
	mustDB(t, db.Exec("ALTER TABLE user_thirds ADD COLUMN third_type text NOT NULL DEFAULT ''"))
	mustDB(t, db.Exec("ALTER TABLE user_tokens ADD COLUMN legacy_token boolean NOT NULL DEFAULT false"))
	mustDB(t, db.Create(&model.Version{Version: 269}))
	return a, db
}

func TestDatabasePasswordFormats(t *testing.T) {
	a, db := database269(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Repeat("a", 32)
	for _, u := range []model.User{
		{Username: "external"}, {Username: "local", Password: string(hash)},
		{Username: "obsolete", Password: old}, {Username: "broken", Password: "unknown-format"},
	} {
		mustDB(t, db.Create(&u))
	}
	err = a.InitializeDatabase(db)
	if err == nil || !strings.Contains(err.Error(), "bcrypt=1 empty=1 legacy=1 unknown=1") || strings.Contains(err.Error(), old) || strings.Contains(err.Error(), "obsolete") {
		t.Fatalf("unexpected password report: %v", err)
	}
	countRows(t, db.Where("password = ?", old), &model.User{}, 1)
	countRows(t, db, &model.Version{}, 1)
	mustDB(t, db.Model(&model.User{}).Where("username IN ?", []string{"obsolete", "broken"}).Update("password", string(hash)))
	if err := a.InitializeDatabase(db); err != nil {
		t.Fatal(err)
	}
	countRows(t, db.Where("password = ?", ""), &model.User{}, 1)
}

func TestDatabaseOAuthCutover(t *testing.T) {
	a, db := database269(t)
	u := model.User{Username: "existing", Email: "local@example.test"}
	mustDB(t, db.Create(&u))
	binding := model.UserThird{}
	binding.FromOauthUser(u.Id, &model.OauthUser{OpenId: "provider-sub", Email: "external@example.test"}, "oidc", "company")
	mustDB(t, db.Create(&binding))
	mustDB(t, db.Model(&binding).UpdateColumn("third_type", "oidc"))
	reject := func() {
		t.Helper()
		if err := a.InitializeDatabase(db); err == nil || !strings.Contains(err.Error(), "1 inconsistent OAuth") {
			t.Fatalf("expected binding conflict, got %v", err)
		}
		if !db.Migrator().HasColumn("user_thirds", "third_type") {
			t.Fatal("lost legacy field on rejection")
		}
		countRows(t, db, &model.Version{}, 1)
	}
	reject()
	mustDB(t, db.Create(&model.Oauth{Op: "company", OauthType: "oidc"}))
	mustDB(t, db.Model(&binding).UpdateColumn("third_type", "other"))
	reject()
	mustDB(t, db.Model(&binding).UpdateColumn("third_type", "oidc"))
	restore := failVersionWrite(t, db)
	if err := a.InitializeDatabase(db); err == nil || !strings.Contains(err.Error(), "injected version failure") {
		t.Fatalf("expected failure: %v", err)
	}
	restore()
	countRows(t, db.Where("third_type = ?", "oidc"), &model.UserThird{}, 1)
	countRows(t, db, &model.Version{}, 1)
	parallelBoot(t, a, db)
	if db.Migrator().HasColumn("user_thirds", "third_type") {
		t.Fatal("retired field still present")
	}
	countRows(t, db, &model.Version{}, 2)
	countRows(t, db.Where("version = ?", DatabaseVersion), &model.Version{}, 1)
	countRows(t, db, &model.User{}, 1)
	countRows(t, db, &model.Group{}, 0)
	countRows(t, db.Where("email = ?", u.Email), &model.User{}, 1)
	var kept model.UserThird
	mustDB(t, db.First(&kept))
	if kept.Op != binding.Op || kept.OauthType != binding.OauthType || kept.UserId != u.Id || kept.OpenId != binding.OpenId || kept.Email != binding.Email {
		t.Fatal("OAuth binding changed")
	}
}

func TestDatabaseSessionCutover(t *testing.T) {
	a, db := database269(t)
	first, second := model.User{Username: "first"}, model.User{Username: "second"}
	mustDB(t, db.Create(&[]*model.User{&first, &second}))
	for _, id := range []string{"handover", "manual", "unbind"} {
		mustDB(t, db.Create(&model.Peer{Id: id, Uuid: "same-uuid", UserId: first.Id, SessionBound: id != "manual"}))
		mustDB(t, db.Exec(`INSERT INTO user_tokens (user_id,token_digest,device_id,device_uuid,expired_at,legacy_token)
 VALUES (?,?,?,?,?,true)`, first.Id, strings.Repeat("a", 64), id, "same-uuid", time.Now().Add(time.Hour).Unix()))
	}
	users := a.Services.UserService
	ctx := context.Background()
	current := users.Issue(ctx, &second, &model.LoginLog{DeviceId: "handover", Uuid: "same-uuid"})
	if current == nil {
		t.Fatal("cannot issue current session")
	}
	checkOwner := func(id string, userID uint, bound bool) {
		t.Helper()
		var peer model.Peer
		mustDB(t, db.Where("id = ?", id).First(&peer))
		if peer.UserId != userID || peer.SessionBound != bound {
			t.Fatalf("device %s owner=%d bound=%t", id, peer.UserId, peer.SessionBound)
		}
	}
	unchanged := func() {
		t.Helper()
		countRows(t, db, &model.Version{}, 1)
		countRows(t, db.Where("legacy_token"), &model.UserToken{}, 3)
		if !db.Migrator().HasColumn("user_thirds", "third_type") {
			t.Fatal("partial OAuth migration")
		}
		checkOwner("handover", first.Id, true)
		checkOwner("unbind", first.Id, true)
	}
	if err := a.InitializeDatabase(db); err == nil || !strings.Contains(err.Error(), "3 active legacy") {
		t.Fatalf("unexpected upgrade result %v", err)
	}
	unchanged()
	mustDB(t, db.Exec("UPDATE user_tokens SET expired_at=? WHERE legacy_token", time.Now().Add(-time.Minute).Unix()))
	restore := failVersionWrite(t, db)
	if err := a.InitializeDatabase(db); err == nil || !strings.Contains(err.Error(), "injected version failure") {
		t.Fatalf("missing injected failure %v", err)
	}
	restore()
	unchanged()
	parallelBoot(t, a, db)
	if db.Migrator().HasColumn("user_tokens", "legacy_token") {
		t.Fatal("legacy flag still present")
	}
	checkOwner("manual", first.Id, false)
	checkOwner("handover", second.Id, true)
	checkOwner("unbind", 0, false)
	countRows(t, db, &model.UserToken{}, 4)
	countRows(t, db, &model.LoginLog{}, 1)
	countRows(t, db, &model.Version{}, 2)
	if _, err := users.Authenticate(ctx, current.Token); err != nil {
		t.Fatal("lost modern session")
	}
}

func TestDatabaseJWTFrom270(t *testing.T) {
	a, db := database269(t)
	mustDB(t, db.Exec("ALTER TABLE user_thirds DROP COLUMN third_type"))
	mustDB(t, db.Create(&model.Version{Version: 270}))
	users := service.New(&a.Config, db, a.Logger, jwt.NewJwt("test-only", time.Hour), nil)
	a.Services = users
	u := model.User{Username: "jwt-user"}
	mustDB(t, db.Create(&u))
	session := users.UserService.Issue(context.Background(), &u, &model.LoginLog{})
	if session == nil || session.JWTProof == "" {
		t.Fatal("missing JWT session")
	}
	for _, field := range []string{"jwt_proof", "token_digest"} {
		mustDB(t, db.Model(&model.UserToken{}).Where("id = ?", session.Id).UpdateColumn(field, "bad"))
		if err := a.InitializeDatabase(db); err == nil || !strings.Contains(err.Error(), "invalid digest or JWT") {
			t.Fatalf("unexpected result %v", err)
		}
		countRows(t, db, &model.Version{}, 2)
		mustDB(t, db.Model(&model.UserToken{}).Where("id = ?", session.Id).UpdateColumns(map[string]any{"jwt_proof": session.JWTProof, "token_digest": session.TokenDigest}))
	}
	if err := a.InitializeDatabase(db); err != nil {
		t.Fatal(err)
	}
	auth, err := users.UserService.Authenticate(context.Background(), session.Token)
	if err != nil || auth.Session.JWTProof != session.JWTProof || auth.Session.ExpiredAt != session.ExpiredAt {
		t.Fatal("changed JWT session")
	}
	countRows(t, db, &model.Version{}, 3)
}
