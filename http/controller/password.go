package controller

import (
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/sirupsen/logrus"
)

type PasswordLogin struct {
	Users    *service.UserService
	Limiter  *utils.LoginLimiter
	Logger   *logrus.Logger
	Validate func(*gin.Context, any) []string
}

func (p PasswordLogin) failed(c *gin.Context, reason string) {
	p.Limiter.RecordFailedAttempt(c.ClientIP())
	p.Logger.Warnf("Login Fail: %s %s %s", reason, c.RemoteIP(), c.ClientIP())
}

// Bind counts bad input once, before either client can try a password.
func (p PasswordLogin) Bind(c *gin.Context, form any) string {
	if err := c.ShouldBindJSON(form); err != nil {
		p.failed(c, "ParamsError")
		return response.TranslateMsg(c, "ParamsError") + err.Error()
	}
	if messages := p.Validate(c, form); len(messages) > 0 {
		p.failed(c, "ParamsError")
		return messages[0]
	}
	return ""
}

func (p PasswordLogin) SignIn(c *gin.Context, attempt service.PasswordAttempt) (*service.SignedIn, error) {
	attempt.Log.Ip = c.ClientIP()
	result, err := p.Users.SignInPassword(c.Request.Context(), attempt)
	if errors.Is(err, service.ErrInvalidCredentials) {
		p.failed(c, err.Error())
	}
	return result, err
}
