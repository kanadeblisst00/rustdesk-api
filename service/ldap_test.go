package service

import (
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	ber "github.com/go-asn1-ber/asn1-ber"
	"github.com/go-ldap/ldap/v3"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestLDAPPasswordLogin(t *testing.T) {
	previousDB, previousConfig, previousLogger, previousService := DB, Config, Logger, AllService
	t.Cleanup(func() { DB, Config, Logger, AllService = previousDB, previousConfig, previousLogger, previousService })
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ldap.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	hash, err := utils.EncryptPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	DB, Logger, AllService = db, logrus.New(), &Service{}
	Logger.SetOutput(io.Discard)

	const base = "dc=example,dc=test"
	const userDN = "uid=member," + base
	const serviceDN = "cn=reader," + base
	const allowGroup = "cn=staff\\, ops," + base
	for _, tc := range []struct {
		name         string
		entries      int
		filtered     bool
		directoryOff bool
		localOff     bool
		checkGroup   bool
		groupMember  bool
		unavailable  bool
		password     string
		want         bool
	}{
		{name: "local only", password: "local-password", want: true},
		{name: "directory outage", unavailable: true, password: "local-password"},
		{name: "ambiguous directory result", entries: 2, password: "local-password"},
		{name: "excluded by directory filter", entries: 1, filtered: true, password: "local-password"},
		{name: "directory account disabled", entries: 1, directoryOff: true, password: "local-password"},
		{name: "directory password rejected", entries: 1, password: "local-password"},
		{name: "group denied", entries: 1, checkGroup: true, password: "local-password"},
		{name: "exact group and valid directory password", entries: 1, checkGroup: true, groupMember: true, password: "directory-password", want: true},
		{name: "local account remains disabled after sync", entries: 1, localOff: true, password: "directory-password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.Where("username = ?", "member").Delete(&model.User{}).Error; err != nil {
				t.Fatal(err)
			}
			user := &model.User{Username: "member", Password: hash, Status: model.COMMON_STATUS_ENABLE}
			if tc.localOff {
				user.Status = model.COMMON_STATUS_DISABLED
			}
			if err := db.Create(user).Error; err != nil {
				t.Fatal(err)
			}

			url := serveTestLDAP(t, func(request *ber.Packet) []*ber.Packet {
				switch request.Tag {
				case ldap.ApplicationBindRequest:
					dn := request.Children[1].Data.String()
					password := request.Children[2].Data.String()
					code := ldap.LDAPResultInvalidCredentials
					if (dn == serviceDN && password == "reader-password") ||
						(dn == userDN && (password == "directory-password" || tc.checkGroup && password == "local-password")) {
						code = ldap.LDAPResultSuccess
					}
					return []*ber.Packet{testLDAPResult(ldap.ApplicationBindResponse, code)}
				case ldap.ApplicationSearchRequest:
					dn := request.Children[0].Data.String()
					scope := request.Children[1].Value
					filter, err := ldap.DecompileFilter(request.Children[6])
					if err != nil {
						t.Error(err)
					}
					result := []*ber.Packet{}
					code := ldap.LDAPResultSuccess
					switch {
					case tc.unavailable:
						code = ldap.LDAPResultUnavailable
					case dn == base && filter == "(uid=member)" && scope == int64(ldap.ScopeWholeSubtree):
						for i := 0; i < tc.entries; i++ {
							result = append(result, testLDAPEntry(userDN, "uid", "member"))
						}
					case dn == userDN && filter == "(&(cn=*)(uid=member))" && scope == int64(ldap.ScopeBaseObject):
						if !tc.filtered {
							enabled := "active"
							if tc.directoryOff {
								enabled = "inactive"
							}
							result = append(result, testLDAPEntry(userDN, "uid", "member", "status", enabled, "mail", "directory@example.test"))
						}
					case dn == allowGroup && scope == int64(ldap.ScopeBaseObject) && filter == "(member="+userDN+")":
						if tc.groupMember {
							result = append(result, testLDAPEntry(allowGroup))
						}
					default:
						t.Errorf("unexpected LDAP search: base %q, scope %v, filter %q", dn, scope, filter)
						code = ldap.LDAPResultProtocolError
					}
					return append(result, testLDAPResult(ldap.ApplicationSearchResultDone, code))
				default:
					t.Errorf("unexpected LDAP operation %d", request.Tag)
					return nil
				}
			})
			Config = &config.Config{Ldap: config.Ldap{
				Enable: true, Url: url, BaseDn: base, BindDn: serviceDN, BindPassword: "reader-password",
				User: config.LdapUser{EnableAttr: "status", EnableAttrValue: "active", Sync: true},
			}}
			if tc.checkGroup {
				Config.Ldap.User.AllowGroup = allowGroup
			}
			users := &UserService{}
			got := users.InfoByUsernamePassword(user.Username, tc.password)
			if (got.Id == user.Id) != tc.want {
				t.Fatalf("login returned account ID %d, want success = %v", got.Id, tc.want)
			}
			stored := users.InfoById(user.Id)
			if stored.Status != user.Status || stored.Password != hash {
				t.Fatalf("login altered the stored password or local status")
			}
			if tc.want && tc.entries == 1 && stored.Email != "directory@example.test" {
				t.Fatal("LDAP profile was not synchronized")
			}
		})
	}
}

func TestLDAPFilterEscaping(t *testing.T) {
	const literal = "*(test)\\\x00"
	want := []string{"(uid=\\2a\\28test\\29\\5c\\00)", "(mail=\\2a\\28test\\29\\5c\\00)"}
	ls := &LdapService{}
	for i, attribute := range []string{"uid", "mail"} {
		if got := ls.filterField(attribute, literal); got != want[i] {
			t.Errorf("filter = %q, want %q", got, want[i])
		}
	}
}

func serveTestLDAP(t *testing.T, respond func(*ber.Packet) []*ber.Packet) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			for {
				message, err := ber.ReadPacket(conn)
				if err != nil || message.Children[1].Tag == ldap.ApplicationUnbindRequest {
					break
				}
				for _, payload := range respond(message.Children[1]) {
					envelope := ber.NewSequence("")
					envelope.AppendChild(message.Children[0])
					envelope.AppendChild(payload)
					if _, err := conn.Write(envelope.Bytes()); err != nil {
						t.Error(err)
						break
					}
				}
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return "ldap://" + listener.Addr().String()
}

func testLDAPResult(tag ber.Tag, code int) *ber.Packet {
	result := ber.Encode(ber.ClassApplication, ber.TypeConstructed, tag, nil, "")
	result.AppendChild(ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagEnumerated, code, ""))
	for range 2 {
		result.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, "", ""))
	}
	return result
}

func testLDAPEntry(dn string, attributes ...string) *ber.Packet {
	entry := ber.Encode(ber.ClassApplication, ber.TypeConstructed, ldap.ApplicationSearchResultEntry, nil, "")
	entry.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, dn, ""))
	list := ber.NewSequence("")
	for i := 0; i < len(attributes); i += 2 {
		attribute := ber.NewSequence("")
		attribute.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, attributes[i], ""))
		values := ber.Encode(ber.ClassUniversal, ber.TypeConstructed, ber.TagSet, nil, "")
		values.AppendChild(ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, attributes[i+1], ""))
		attribute.AppendChild(values)
		list.AppendChild(attribute)
	}
	entry.AppendChild(list)
	return entry
}
