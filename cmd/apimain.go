package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/http"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/lejianwen/rustdesk-api/v2/lib/jwt"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	"github.com/lejianwen/rustdesk-api/v2/lib/logger"
	"github.com/lejianwen/rustdesk-api/v2/lib/orm"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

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

type application struct {
	app.Runtime
	ConfigPath string
	DB         *gorm.DB
	Jwt        *jwt.Jwt
}

func (a *application) command() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "apimain",
		Short: "RUSTDESK API SERVER",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return a.initialize()
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			a.Logger.Info("API SERVER START")
			return http.ApiInit(&a.Runtime)
		},
	}

	resetPwdCmd := &cobra.Command{
		Use:     "reset-admin-pwd [pwd]",
		Example: "reset-admin-pwd 123456",
		Short:   "Reset Admin Password",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.resetUserPassword(1, args[0])
		},
	}

	resetUserPwdCmd := &cobra.Command{
		Use:     "reset-pwd [userId] [pwd]",
		Example: "reset-pwd 2 123456",
		Short:   "Reset User Password",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			uid, err := strconv.ParseUint(args[0], 10, strconv.IntSize)
			if err != nil || uid == 0 {
				return errors.New("user ID must be a positive integer")
			}
			return a.resetUserPassword(uint(uid), args[1])
		},
	}

	rootCmd.PersistentFlags().StringVarP(&a.ConfigPath, "config", "c", "./conf/config.yaml", "choose config file")
	rootCmd.AddCommand(resetPwdCmd, resetUserPwdCmd)
	return rootCmd
}

func (a *application) resetUserPassword(userID uint, password string) error {
	users := a.Services.UserService
	user := users.InfoById(userID)
	if user.Id == 0 {
		return errors.New("user not found")
	}
	if err := users.ChangePassword(user, password); err != nil {
		return fmt.Errorf("reset password: %w", err)
	}
	a.Logger.Info("reset password success")
	return nil
}

func main() {
	a := &application{}
	rootCmd := a.command()
	if err := rootCmd.Execute(); err != nil {
		if a.Logger != nil {
			a.Logger.Error(err)
		}
		os.Exit(1)
	}
}

func (a *application) initialize() error {
	//配置解析
	config.Init(&a.Config, a.ConfigPath)

	//日志
	a.Logger = logger.New(&logger.Config{
		Path:         a.Config.Logger.Path,
		Level:        a.Config.Logger.Level,
		ReportCaller: a.Config.Logger.ReportCaller,
	})

	a.Localizer = app.NewLocalizer(a.Config.Gin.ResourcesPath, a.Config.Lang)

	db, err := openDatabase(&a.Config, a.Logger)
	if err != nil {
		return err
	}
	a.DB = db

	//validator
	a.Validator = app.NewValidator(a.Config.Lang)

	//jwt
	a.Jwt = jwt.NewJwt(a.Config.Jwt.Key, a.Config.Jwt.ExpireDuration)
	//locker
	locker := lock.NewLocal()

	//service
	a.Services = service.New(&a.Config, a.DB, a.Logger, a.Jwt, locker)

	a.LoginLimiter = utils.NewLoginLimiter(utils.SecurityPolicy{
		CaptchaThreshold: a.Config.App.CaptchaThreshold,
		BanThreshold:     a.Config.App.BanThreshold,
		AttemptsWindow:   10 * time.Minute,
		BanDuration:      30 * time.Minute,
	})
	a.LoginLimiter.RegisterProvider(utils.B64StringCaptchaProvider{})
	return a.InitializeDatabase(a.DB)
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
