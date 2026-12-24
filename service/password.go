package service

import (
	"context"
	"errors"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/utils"
)

var (
	ErrInvalidCredentials = errors.New("UsernameOrPasswordError")
	ErrDisabledUser       = errors.New("UserDisabled")
)

type PasswordAttempt struct {
	Username, Password string
	Log                model.LoginLog
}

func (us *UserService) SignInPassword(ctx context.Context, attempt PasswordAttempt) (*SignedIn, error) {
	if us.cfg.App.DisablePwdLogin {
		return nil, errors.New("PwdLoginDisabled")
	}
	user := us.InfoByUsernamePassword(ctx, attempt.Username, attempt.Password)
	if user.Id == 0 {
		return nil, ErrInvalidCredentials
	}
	if !us.CheckUserEnable(user) {
		return nil, ErrDisabledUser
	}
	attempt.Log.Type = model.LoginLogTypeAccount
	session := us.Issue(ctx, user, &attempt.Log)
	if session == nil {
		return nil, ErrSessionIssue
	}
	return &SignedIn{User: user, Session: session}, nil
}

// InfoByUsernamePassword 根据用户名密码取用户信息
func (us *UserService) InfoByUsernamePassword(ctx context.Context, username, password string) *model.User {
	if us.cfg.Ldap.Enable {
		u, err := us.ldap.Authenticate(username, password)
		if err == nil {
			return u
		}
		if !errors.Is(err, ErrLdapUserNotFound) {
			us.logger.WithError(err).Warn("LDAP authentication failed")
			return &model.User{}
		}
	}
	u := &model.User{}
	us.db.WithContext(ctx).Where("username = ?", username).First(u)
	if u.Id == 0 {
		return u
	}
	// A case-insensitive database collation can match a different spelling.
	// Check that stored username too before treating the account as local-only.
	if us.cfg.Ldap.Enable && username != u.Username {
		_, err := us.ldap.GetUserInfoByUsernameLdap(u.Username)
		if !errors.Is(err, ErrLdapUserNotFound) {
			return &model.User{}
		}
	}
	if !utils.VerifyPassword(u.Password, password) {
		return &model.User{}
	}
	return u
}
