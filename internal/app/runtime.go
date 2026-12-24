// Package app holds the dependencies of a single running API instance.
package app

import (
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/sirupsen/logrus"
)

type Localizer func(string) *i18n.Localizer

type Runtime struct {
	Config       config.Config
	Logger       *logrus.Logger
	Services     *service.Service
	Validator    *Validator
	Localizer    Localizer
	LoginLimiter *utils.LoginLimiter
}
