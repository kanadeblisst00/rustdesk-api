package config

import "time"

type Gin struct {
	ReadHeaderTimeout time.Duration `mapstructure:"read-header-timeout"`
	ReadTimeout       time.Duration `mapstructure:"read-timeout"`
	WriteTimeout      time.Duration `mapstructure:"write-timeout"`
	IdleTimeout       time.Duration `mapstructure:"idle-timeout"`
	MaxBodyBytes      int64         `mapstructure:"max-body-bytes"`
	ApiAddr           string        `mapstructure:"api-addr"`
	AdminAddr         string        `mapstructure:"admin-addr"`
	Mode              string
	ResourcesPath     string `mapstructure:"resources-path"`
	TrustProxy        string `mapstructure:"trust-proxy"`
}

func (g Gin) BodyLimit() int64 {
	if g.MaxBodyBytes > 0 {
		return g.MaxBodyBytes
	}
	return 8 << 20
}
