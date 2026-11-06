package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/http"
	"github.com/lejianwen/rustdesk-api/v2/lib/cache"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	"github.com/lejianwen/rustdesk-api/v2/lib/logger"
	"github.com/lejianwen/rustdesk-api/v2/lib/orm"
	"github.com/lejianwen/rustdesk-api/v2/lib/upload"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const DatabaseVersion = 269

// @title 管理系统API
// @version 1.0
// @description 接口
// @basePath /api
// @securityDefinitions.apikey token
// @in header
// @name api-token
// @securitydefinitions.apikey BearerAuth
// @in header
// @name Authorization

var rootCmd = &cobra.Command{
	Use:   "apimain",
	Short: "RUSTDESK API SERVER",
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		return InitGlobal()
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		global.Logger.Info("API SERVER START")
		return http.ApiInit()
	},
}

var resetPwdCmd = &cobra.Command{
	Use:     "reset-admin-pwd [pwd]",
	Example: "reset-admin-pwd 123456",
	Short:   "Reset Admin Password",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return resetUserPassword(1, args[0])
	},
}

var resetUserPwdCmd = &cobra.Command{
	Use:     "reset-pwd [userId] [pwd]",
	Example: "reset-pwd 2 123456",
	Short:   "Reset User Password",
	Args:    cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		uid, err := strconv.ParseUint(args[0], 10, strconv.IntSize)
		if err != nil || uid == 0 {
			return errors.New("user ID must be a positive integer")
		}
		return resetUserPassword(uint(uid), args[1])
	},
}

func resetUserPassword(userID uint, password string) error {
	users := service.AllService.UserService
	user := users.InfoById(userID)
	if user.Id == 0 {
		return errors.New("user not found")
	}
	if err := users.UpdatePassword(user, password); err != nil {
		return fmt.Errorf("reset password: %w", err)
	}
	global.Logger.Info("reset password success")
	return nil
}

func init() {
	rootCmd.PersistentFlags().StringVarP(&global.ConfigPath, "config", "c", "./conf/config.yaml", "choose config file")
	rootCmd.AddCommand(resetPwdCmd, resetUserPwdCmd)
}
func main() {
	if err := rootCmd.Execute(); err != nil {
		if global.Logger != nil {
			global.Logger.Error(err)
		}
		os.Exit(1)
	}
}

func InitGlobal() error {
	//配置解析
	global.Viper = config.Init(&global.Config, global.ConfigPath)

	//日志
	global.Logger = logger.New(&logger.Config{
		Path:         global.Config.Logger.Path,
		Level:        global.Config.Logger.Level,
		ReportCaller: global.Config.Logger.ReportCaller,
	})

	global.InitI18n()

	//redis
	global.Redis = redis.NewClient(&redis.Options{
		Addr:     global.Config.Redis.Addr,
		Password: global.Config.Redis.Password,
		DB:       global.Config.Redis.Db,
	})

	//cache
	if global.Config.Cache.Type == cache.TypeFile {
		fc := cache.NewFileCache()
		fc.SetDir(global.Config.Cache.FileDir)
		global.Cache = fc
	} else if global.Config.Cache.Type == cache.TypeRedis {
		global.Cache = cache.NewRedis(&redis.Options{
			Addr:     global.Config.Cache.RedisAddr,
			Password: global.Config.Cache.RedisPwd,
			DB:       global.Config.Cache.RedisDb,
		})
	}
	db, err := openDatabase(&global.Config, global.Logger)
	if err != nil {
		return err
	}
	global.DB = db

	//validator
	global.ApiInitValidator()

	//oss
	global.Oss = &upload.Oss{
		AccessKeyId:     global.Config.Oss.AccessKeyId,
		AccessKeySecret: global.Config.Oss.AccessKeySecret,
		Host:            global.Config.Oss.Host,
		CallbackUrl:     global.Config.Oss.CallbackUrl,
		ExpireTime:      global.Config.Oss.ExpireTime,
		MaxByte:         global.Config.Oss.MaxByte,
	}

	//jwt
	//fmt.Println(global.Config.Jwt.PrivateKey)
	global.Jwt = jwt.NewJwt(global.Config.Jwt.Key, global.Config.Jwt.ExpireDuration)
	//locker
	global.Lock = lock.NewLocal()

	//service
	service.New(&global.Config, global.DB, global.Logger, global.Jwt, global.Lock)

	global.LoginLimiter = utils.NewLoginLimiter(utils.SecurityPolicy{
		CaptchaThreshold: global.Config.App.CaptchaThreshold,
		BanThreshold:     global.Config.App.BanThreshold,
		AttemptsWindow:   10 * time.Minute,
		BanDuration:      30 * time.Minute,
	})
	global.LoginLimiter.RegisterProvider(utils.B64StringCaptchaProvider{})
	return DatabaseAutoUpdate()
}

func openDatabase(cfg *config.Config, logWriter gormlogger.Writer) (*gorm.DB, error) {
	var db *gorm.DB
	var err error
	switch cfg.Gorm.Type {
	case config.TypePostgresql:
		db, err = orm.NewPostgresql(&orm.PostgresqlConfig{
			Dsn:          cfg.Postgresql.DSN(),
			MaxIdleConns: cfg.Gorm.MaxIdleConns,
			MaxOpenConns: cfg.Gorm.MaxOpenConns,
		}, logWriter)
	case "", config.TypeSqlite:
		db, err = orm.NewSqlite(&orm.SqliteConfig{
			MaxIdleConns: cfg.Gorm.MaxIdleConns,
			MaxOpenConns: cfg.Gorm.MaxOpenConns,
		}, logWriter)
	default:
		return nil, fmt.Errorf("unsupported gorm.type %q (use %s or %s)", cfg.Gorm.Type, config.TypePostgresql, config.TypeSqlite)
	}
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", cfg.Gorm.Type, err)
	}
	return db, nil
}

func DatabaseAutoUpdate() error {
	version := DatabaseVersion

	db := global.DB

	var previous model.Version
	if db.Migrator().HasTable(&model.Version{}) {
		if err := db.Last(&previous).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("读取数据库版本失败: %w", err)
		}
	}
	if previous.Version >= uint(version) {
		return nil
	}
	return Migrate(uint(version))
}

func Migrate(version uint) error {
	global.Logger.Info("Migrating....", version)
	err := global.DB.AutoMigrate(
		&model.Version{},
		&model.User{},
		&model.UserToken{},
		&model.Tag{},
		&model.AddressBook{},
		&model.Group{},
		&model.UserThird{},
		&model.Oauth{},
		&model.LoginLog{},
		&model.ShareRecord{},
		&model.AuditConn{},
		&model.AuditFile{},
		&model.AuditReceipt{},
		&model.AddressBookCollection{},
		&model.AddressBookCollectionRule{},
		&model.ServerCmd{},
		&model.DeviceGroup{},
	)
	if err != nil {
		return fmt.Errorf("迁移数据库结构失败: %w", err)
	}

	var initialPassword string
	err = global.DB.Transaction(func(tx *gorm.DB) error {
		// Serialize data migrations and recheck the version after taking the lock.
		lockSQL := "UPDATE versions SET id = id WHERE 1 = 0"
		if tx.Dialector.Name() == "postgres" {
			lockSQL = "LOCK TABLE versions IN SHARE ROW EXCLUSIVE MODE"
		}
		if err := tx.Exec(lockSQL).Error; err != nil {
			return err
		}
		var previous model.Version
		if err := tx.Last(&previous).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if previous.Version >= version {
			return nil
		}
		if err := service.MigratePeerIdentity(tx); err != nil {
			return fmt.Errorf("迁移设备唯一标识失败: %w", err)
		}
		if previous.Id != 0 && previous.Version < 245 {
			for _, query := range []string{
				"update oauths set oauth_type = op",
				"update oauths set issuer = 'https://accounts.google.com' where op = 'google'",
				"update user_thirds set oauth_type = third_type, op = third_type",
			} {
				if err := tx.Exec(query).Error; err != nil {
					return err
				}
			}
			var googleBindings []model.UserThird
			if err := tx.Where("oauth_type = ?", "google").Find(&googleBindings).Error; err != nil {
				return err
			}
			for _, binding := range googleBindings {
				if binding.UserId > 0 {
					if err := tx.Model(&model.User{}).Where("id = ?", binding.UserId).Update("email", binding.OpenId).Error; err != nil {
						return err
					}
				}
			}
		}
		if previous.Id != 0 && previous.Version < 246 {
			if err := tx.Exec("update oauths set issuer = 'https://accounts.google.com' where op = 'google' and issuer is null").Error; err != nil {
				return err
			}
		}
		if err := service.MigrateSessionTokens(tx, global.Jwt); err != nil {
			return fmt.Errorf("迁移会话令牌摘要: %w", err)
		}

		if previous.Id == 0 {
			localizer := global.Localizer("")
			defaultName, _ := localizer.LocalizeMessage(&i18n.Message{ID: "DefaultGroup"})
			shareName, _ := localizer.LocalizeMessage(&i18n.Message{ID: "ShareGroup"})
			defaultGroup := &model.Group{Name: defaultName, Type: model.GroupTypeDefault}
			if err := tx.Create(defaultGroup).Error; err != nil {
				return err
			}
			if err := tx.Create(&model.Group{Name: shareName, Type: model.GroupTypeShare}).Error; err != nil {
				return err
			}

			initialPassword = utils.RandomString(8)
			if initialPassword == "" {
				return errors.New("生成初始管理员密码失败")
			}
			passwordHash, err := utils.EncryptPassword(initialPassword)
			if err != nil {
				return err
			}
			isAdmin := true
			if err := tx.Create(&model.User{
				Username: "admin", Nickname: "Admin", Status: model.COMMON_STATUS_ENABLE,
				IsAdmin: &isAdmin, GroupId: defaultGroup.Id, Password: passwordHash,
			}).Error; err != nil {
				return err
			}
		}
		return tx.Create(&model.Version{Version: version}).Error
	})
	if err != nil {
		return fmt.Errorf("保存数据库版本和初始数据失败: %w", err)
	}
	if initialPassword != "" {
		global.Logger.Info("Admin Password Is: ", initialPassword)
	}
	return nil
}
