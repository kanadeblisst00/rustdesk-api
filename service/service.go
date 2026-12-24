package service

import (
	"time"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Service struct {
	UserService        *UserService
	AddressBookService *AddressBookService
	TagService         *TagService
	PeerService        *PeerService
	GroupService       *GroupService
	OauthService       *OauthService
	LoginLogService    *LoginLogService
	AuditService       *AuditService
	ShareRecordService *ShareRecordService
	ServerCmdService   *ServerCmdService
	LdapService        *LdapService
	AppService         *AppService
}

// AllService is the HTTP application's composition root during migration.
var AllService *Service

type sessionStore struct {
	db     *gorm.DB
	signer *jwt.Jwt
}

func New(cfg *config.Config, db *gorm.DB, logger *log.Logger, signer *jwt.Jwt, locker lock.Locker) *Service {
	sessions := &sessionStore{db: db, signer: signer}
	accounts := &accountStore{db: db}
	directory := &LdapService{accounts: accounts, cfg: &cfg.Ldap}
	oauth := &OauthService{db: db, cfg: cfg, logger: logger, lock: locker}
	return &Service{
		UserService:        &UserService{accountStore: accounts, sessions: sessions, cfg: cfg, logger: logger, lock: locker, ldap: directory, oauth: oauth},
		AddressBookService: &AddressBookService{db: db},
		TagService:         &TagService{db: db},
		PeerService:        &PeerService{db: db, sessions: sessions},
		GroupService:       &GroupService{db: db},
		OauthService:       oauth,
		LoginLogService:    &LoginLogService{db: db},
		AuditService:       &AuditService{db: db},
		ShareRecordService: &ShareRecordService{db: db},
		ServerCmdService:   &ServerCmdService{db: db, logger: logger},
		LdapService:        directory,
		AppService:         &AppService{startTime: time.Now().Format("2006-01-02 15:04:05")},
	}
}

const MaxPageSize uint = 1000
const MaxPage uint = 1000000

// NormalizePagination bounds both allocations and arithmetic on 32/64-bit hosts.
func NormalizePagination(page, pageSize uint) (uint, uint) {
	if page == 0 {
		page = 1
	}
	if page > MaxPage {
		page = MaxPage
	}
	if pageSize == 0 {
		pageSize = 10
	}
	if pageSize > MaxPageSize {
		pageSize = MaxPageSize
	}
	return page, pageSize
}

func Paginate(page, pageSize uint) func(db *gorm.DB) *gorm.DB {
	page, pageSize = NormalizePagination(page, pageSize)
	return func(db *gorm.DB) *gorm.DB {
		return db.Order(clause.OrderByColumn{Column: clause.Column{Name: clause.PrimaryKey}}).
			Offset(int((page - 1) * pageSize)).Limit(int(pageSize))
	}
}
