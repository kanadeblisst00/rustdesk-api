package app

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"gorm.io/gorm"
)

const (
	minimumDatabaseVersion = 269
	DatabaseVersion        = 271
)

func databaseModels() []any {
	return []any{
		&model.Version{}, &model.User{}, &model.UserToken{}, &model.Peer{},
		&model.Tag{}, &model.AddressBook{}, &model.Group{}, &model.UserThird{},
		&model.Oauth{}, &model.LoginLog{}, &model.ShareRecord{}, &model.AuditConn{},
		&model.AuditFile{}, &model.AuditReceipt{}, &model.AddressBookCollection{},
		&model.AddressBookCollectionRule{}, &model.ServerCmd{}, &model.DeviceGroup{},
	}
}

// Lock before inspecting the schema. On first boot even the versions table
// does not exist yet. All metadata reads and DDL must use the same connection.
func migrationTransaction(db *gorm.DB, run func(*gorm.DB) error) error {
	switch db.Dialector.Name() {
	case "postgres":
		return db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(current_schema()), hashtext('rustdesk-api.schema'))").Error; err != nil {
				return err
			}
			return run(tx)
		}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	case "sqlite":
		return db.Connection(func(conn *gorm.DB) error {
			tx := conn.Session(&gorm.Session{SkipDefaultTransaction: true})
			if err := tx.Exec("BEGIN IMMEDIATE").Error; err != nil {
				return err
			}
			committed := false
			defer func() {
				if !committed {
					tx.Exec("ROLLBACK")
				}
			}()
			if err := run(tx); err != nil {
				return err
			}
			err := tx.Exec("COMMIT").Error
			committed = err == nil
			return err
		})
	default:
		return fmt.Errorf("unsupported migration dialect %q", db.Dialector.Name())
	}
}

// InitializeDatabase bootstraps empty databases and checks existing ones before serving requests.
func (a *Runtime) InitializeDatabase(db *gorm.DB) error {
	var initialPassword string
	err := migrationTransaction(db, func(tx *gorm.DB) error {
		tables, err := tx.Migrator().GetTables()
		if err != nil {
			return err
		}
		if len(tables) == 0 {
			if err := tx.Migrator().CreateTable(databaseModels()...); err != nil {
				return err
			}
			initialPassword, err = a.seedDatabase(tx)
			if err != nil {
				return err
			}
			return tx.Create(&model.Version{Version: DatabaseVersion}).Error
		}
		if !slices.Contains(tables, "versions") {
			return errors.New("non-empty database has no versions table")
		}
		var previous model.Version
		if err := tx.Last(&previous).Error; err != nil {
			return fmt.Errorf("cannot read database version: %w", err)
		}
		if previous.Id == 0 || previous.Version < minimumDatabaseVersion || previous.Version > DatabaseVersion {
			return fmt.Errorf("unsupported database version %d (expected %d..%d)", previous.Version, minimumDatabaseVersion, DatabaseVersion)
		}
		if err := validateDatabase(tx, tables, previous.Version); err != nil {
			return err
		}
		if previous.Version == DatabaseVersion {
			return nil
		}
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("LOCK TABLE users, oauths, user_thirds, user_tokens, peers IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				return err
			}
		}
		if err := a.upgradeDatabase(tx, previous.Version); err != nil {
			return err
		}
		return tx.Create(&model.Version{Version: DatabaseVersion}).Error
	})
	if err != nil {
		return fmt.Errorf("database initialization failed: %w", err)
	}
	if initialPassword != "" {
		a.Logger.Info("Admin Password Is: ", initialPassword)
	}
	return nil
}

// Read column names without fetching any account or session data. Existing
// databases must be validated before any migration is allowed to write.
func validateDatabase(tx *gorm.DB, tables []string, version uint) error {
	// Avoid caching a SELECT * result across a PostgreSQL column removal.
	query := `SELECT t.name AS table_name, c.name AS column_name
 FROM sqlite_master t JOIN pragma_table_info(t.name) c WHERE t.type='table'`
	if tx.Dialector.Name() == "postgres" {
		query = `SELECT table_name,column_name FROM information_schema.columns WHERE table_schema=current_schema()`
	}
	var fields []struct{ TableName, ColumnName string }
	if err := tx.Raw(query).Scan(&fields).Error; err != nil {
		return err
	}
	byTable := make(map[string][]string)
	for _, field := range fields {
		byTable[field.TableName] = append(byTable[field.TableName], field.ColumnName)
	}
	for _, m := range databaseModels() {
		stmt := &gorm.Statement{DB: tx}
		if err := stmt.Parse(m); err != nil {
			return err
		}
		if !slices.Contains(tables, stmt.Table) {
			return fmt.Errorf("missing table %s", stmt.Table)
		}
		columns := byTable[stmt.Table]
		if stmt.Table == "user_thirds" && slices.Contains(columns, "third_type") != (version < 270) {
			return fmt.Errorf("user_thirds.third_type does not match version %d", version)
		}
		for _, name := range stmt.Schema.DBNames {
			if !slices.Contains(columns, name) {
				return fmt.Errorf("missing column %s.%s", stmt.Table, name)
			}
		}
		if stmt.Table == "user_tokens" && slices.Contains(columns, "legacy_token") != (version < 271) {
			return fmt.Errorf("user_tokens.legacy_token does not match version %d", version)
		}
		if stmt.Table == "user_tokens" && slices.Contains(columns, "token") {
			return errors.New("unexpected plaintext user_tokens.token column")
		}
	}
	return validatePeerIndex(tx)
}

// HasIndex only checks the name. A partial, composite or non-unique index
// would leave concurrent first reports without a conflict target.
func validatePeerIndex(tx *gorm.DB) error {
	query := `SELECT EXISTS (
 SELECT 1 FROM pragma_index_list('peers') i
 WHERE i.name='uidx_peers_id' AND i."unique"=1 AND i.partial=0
 AND (SELECT count(*) FROM pragma_index_info(i.name))=1
 AND (SELECT name FROM pragma_index_info(i.name))='id')`
	if tx.Dialector.Name() == "postgres" {
		query = `SELECT EXISTS (
 SELECT 1 FROM pg_index i JOIN pg_class idx ON idx.oid=i.indexrelid
 JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=i.indkey[0]
 WHERE i.indrelid='peers'::regclass AND idx.relname='uidx_peers_id'
 AND i.indisunique AND i.indisvalid AND i.indimmediate AND i.indpred IS NULL
 AND i.indnatts=1 AND a.attname='id')`
	}
	var valid bool
	if err := tx.Raw(query).Scan(&valid).Error; err != nil {
		return err
	}
	if !valid {
		return errors.New("expected unique index uidx_peers_id on peers(id)")
	}
	return nil
}

func (a *Runtime) seedDatabase(tx *gorm.DB) (string, error) {
	localizer := a.Localizer("")
	defaultName, _ := localizer.LocalizeMessage(&i18n.Message{ID: "DefaultGroup"})
	shareName, _ := localizer.LocalizeMessage(&i18n.Message{ID: "ShareGroup"})
	defaultGroup := &model.Group{Name: defaultName, Type: model.GroupTypeDefault}
	if err := tx.Create(defaultGroup).Error; err != nil {
		return "", err
	}
	if err := tx.Create(&model.Group{Name: shareName, Type: model.GroupTypeShare}).Error; err != nil {
		return "", err
	}

	initialPassword := utils.RandomString(8)
	if initialPassword == "" {
		return "", errors.New("生成初始管理员密码失败")
	}
	passwordHash, err := utils.EncryptPassword(initialPassword)
	if err != nil {
		return "", err
	}
	isAdmin := true
	if err := tx.Create(&model.User{
		Username: "admin", Nickname: "Admin", Status: model.COMMON_STATUS_ENABLE,
		IsAdmin: &isAdmin, GroupId: defaultGroup.Id, Password: passwordHash,
	}).Error; err != nil {
		return "", err
	}
	return initialPassword, nil
}
