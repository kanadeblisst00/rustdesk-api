package config

import (
	"fmt"
	"strings"
)

const (
	TypeSqlite     = "sqlite"
	TypePostgresql = "postgresql"
)

type Gorm struct {
	Type         string `mapstructure:"type"`
	MaxIdleConns int    `mapstructure:"max-idle-conns"`
	MaxOpenConns int    `mapstructure:"max-open-conns"`
}

type Postgresql struct {
	Host     string `mapstructure:"host"`
	Port     string `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
	Dbname   string `mapstructure:"dbname"`
	Sslmode  string `mapstructure:"sslmode"`   // "disable", "require", "verify-ca", "verify-full"
	TimeZone string `mapstructure:"time-zone"` // e.g., "Asia/Shanghai"
}

// DSN quotes each value according to the PostgreSQL keyword/value format.
func (p Postgresql) DSN() string {
	escape := strings.NewReplacer(`\`, `\\`, "'", `\'`)
	return fmt.Sprintf("host='%s' port='%s' user='%s' password='%s' dbname='%s' sslmode='%s' timezone='%s'",
		escape.Replace(p.Host), escape.Replace(p.Port), escape.Replace(p.User), escape.Replace(p.Password),
		escape.Replace(p.Dbname), escape.Replace(p.Sslmode), escape.Replace(p.TimeZone))
}
