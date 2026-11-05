package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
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
	serverTLS, caFile := testLDAPTLS(t, net.IPv4(127, 0, 0, 1))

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

			url := serveTestLDAP(t, "ldap", serverTLS, func(request *ber.Packet) []*ber.Packet {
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
				Enable: true, Url: url, TlsCaFile: caFile, BaseDn: base, BindDn: serviceDN, BindPassword: "reader-password",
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

func TestLDAPTransport(t *testing.T) {
	trustedTLS, caFile := testLDAPTLS(t, net.IPv4(127, 0, 0, 1))
	mismatchedTLS, mismatchedCA := testLDAPTLS(t, net.IPv4(127, 0, 0, 2))
	for _, tc := range []struct {
		name   string
		scheme string
		server *tls.Config
		caFile string
	}{
		{name: "verified StartTLS", scheme: "ldap", server: trustedTLS, caFile: caFile},
		{name: "verified LDAPS", scheme: "ldaps", server: trustedTLS, caFile: caFile},
		{name: "StartTLS refused", scheme: "ldap"},
		{name: "StartTLS untrusted CA", scheme: "ldap", server: trustedTLS},
		{name: "StartTLS hostname mismatch", scheme: "ldap", server: mismatchedTLS, caFile: mismatchedCA},
		{name: "LDAPS untrusted CA", scheme: "ldaps", server: trustedTLS},
		{name: "LDAPS hostname mismatch", scheme: "ldaps", server: mismatchedTLS, caFile: mismatchedCA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantBind := tc.server == trustedTLS && tc.caFile == caFile
			url := serveTestLDAP(t, tc.scheme, tc.server, func(request *ber.Packet) []*ber.Packet {
				if !wantBind || request.Tag != ldap.ApplicationBindRequest {
					t.Errorf("unexpected LDAP operation %d", request.Tag)
				}
				return []*ber.Packet{testLDAPResult(ldap.ApplicationBindResponse, ldap.LDAPResultSuccess)}
			})
			cfg := &config.Ldap{Url: url, TlsCaFile: tc.caFile}
			conn, err := (&LdapService{}).connectAndBind(cfg, "cn=reader", "test-password")
			if conn != nil {
				defer conn.Close()
			}
			if wantBind {
				if err != nil {
					t.Fatal(err)
				}
				if state, ok := conn.TLSConnectionState(); !ok || len(state.VerifiedChains) == 0 {
					t.Fatal("bind succeeded without a verified TLS connection")
				}
			} else if !errors.Is(err, ErrLdapTlsFailed) || conn != nil {
				t.Fatalf("got connection = %t, error = %v, want TLS failure", conn != nil, err)
			}
		})
	}
}

func TestLDAPBindTimeout(t *testing.T) {
	serverTLS, caFile := testLDAPTLS(t, net.IPv4(127, 0, 0, 1))
	url := serveTestLDAP(t, "ldaps", serverTLS, func(request *ber.Packet) []*ber.Packet {
		if request.Tag != ldap.ApplicationBindRequest {
			t.Errorf("unexpected LDAP operation %d", request.Tag)
		}
		return nil
	})
	started := time.Now()
	conn, err := (&LdapService{}).connectAndBind(&config.Ldap{Url: url, TlsCaFile: caFile}, "cn=reader", "test-password")
	if conn != nil {
		conn.Close()
	}
	if elapsed := time.Since(started); !errors.Is(err, ErrLdapBindService) ||
		elapsed < ldapConnectionTimeout-time.Second || elapsed > ldapConnectionTimeout+3*time.Second {
		t.Fatalf("stalled bind returned %v after %v, want a bounded bind failure", err, elapsed)
	}
}

func testLDAPTLS(t *testing.T, ip net.IP) (*tls.Config, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{ip}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, caFile
}

func serveTestLDAP(t *testing.T, scheme string, serverTLS *tls.Config, respond func(*ber.Packet) []*ber.Packet) string {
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
			serveTestLDAPConnection(t, conn, scheme, serverTLS, respond)
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return scheme + "://" + listener.Addr().String()
}

func serveTestLDAPConnection(t *testing.T, raw net.Conn, scheme string, serverTLS *tls.Config, respond func(*ber.Packet) []*ber.Packet) {
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(2 * ldapConnectionTimeout))
	if scheme == "ldap" {
		message, err := ber.ReadPacket(raw)
		if err != nil {
			return
		}
		request := message.Children[1]
		if request.Tag != ldap.ApplicationExtendedRequest ||
			request.Children[0].Data.String() != "1.3.6.1.4.1.1466.20037" {
			t.Errorf("expected StartTLS before any LDAP operation, got tag %d", request.Tag)
			return
		}
		code := ldap.LDAPResultSuccess
		if serverTLS == nil {
			code = ldap.LDAPResultUnavailable
		}
		payload := testLDAPResult(ldap.ApplicationExtendedResponse, code)
		if err := writeTestLDAPResponse(raw, message.Children[0], payload); err != nil {
			t.Error(err)
			return
		}
		if serverTLS == nil {
			// Leave the connection open to detect an attempted plaintext fallback.
			if _, err := ber.ReadPacket(raw); err == nil {
				t.Error("received an LDAP operation after refusing StartTLS")
			}
			return
		}
	}

	conn := tls.Server(raw, serverTLS)
	for {
		message, err := ber.ReadPacket(conn)
		if err != nil || message.Children[1].Tag == ldap.ApplicationUnbindRequest {
			return
		}
		for _, payload := range respond(message.Children[1]) {
			if err := writeTestLDAPResponse(conn, message.Children[0], payload); err != nil {
				t.Error(err)
				return
			}
		}
	}
}

func writeTestLDAPResponse(conn net.Conn, messageID, payload *ber.Packet) error {
	envelope := ber.NewSequence("")
	envelope.AppendChild(messageID)
	envelope.AppendChild(payload)
	_, err := conn.Write(envelope.Bytes())
	return err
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
