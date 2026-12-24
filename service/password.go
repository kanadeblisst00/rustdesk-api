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

type SignedIn struct {
	User    *model.User
	Session *model.UserToken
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
	ok, newHash, err := utils.VerifyPassword(u.Password, password)
	if err != nil || !ok {
		return &model.User{}
	}
	if newHash != "" {
		// A concurrent reset must not be overwritten by a legacy hash upgrade.
		result := us.db.WithContext(ctx).Model(&model.User{}).Where("id = ? AND password = ?", u.Id, u.Password).
			Update("password", newHash)
		if result.Error == nil && result.RowsAffected == 1 {
			u.Password = newHash
		} else if result.Error == nil {
			current := us.InfoById(u.Id)
			if valid, _, err := utils.VerifyPassword(current.Password, password); current.Id == 0 || err != nil || !valid {
				return &model.User{}
			}
			return current
		}
	}
	return u
}
