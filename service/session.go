package service

import (
	"context"
	cryptorand "crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"gorm.io/gorm"
)

type SignedIn struct {
	User    *model.User
	Session *model.UserToken
}

const opaqueTokenBytes = 32

var ErrInvalidSession = errors.New("NeedLogin")

// Authenticate is read-only so optional authentication cannot extend a session.
func (us *UserService) Authenticate(ctx context.Context, token string) (*SignedIn, error) {
	if token == "" || (!us.sessions.jwtEnabled() && len(token) != 2*opaqueTokenBytes) {
		return nil, ErrInvalidSession
	}
	db := us.db.WithContext(ctx)
	var session model.UserToken
	if err := db.Where("token_digest = ?", tokenDigest(token)).First(&session).Error; err != nil || !us.sessions.activeSession(&session, time.Now().Unix()) {
		return nil, ErrInvalidSession
	}
	var user model.User
	if err := db.First(&user, "id = ?", session.UserId).Error; err != nil {
		return nil, ErrInvalidSession
	}
	if !us.CheckUserEnable(&user) {
		return nil, ErrDisabledUser
	}
	return &SignedIn{User: &user, Session: &session}, nil
}

// GenerateToken 生成token
func (us *UserService) GenerateToken(u *model.User) string {
	if us.sessions.jwtEnabled() {
		return us.sessions.signer.GenerateToken(u.Id)
	}
	var token [opaqueTokenBytes]byte
	if _, err := cryptorand.Read(token[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(token[:])
}

var errCredentialsChanged = errors.New("account credentials changed")

// lockSessionUser serializes password changes with session issuance, including
// on SQLite where SELECT FOR UPDATE is unavailable.
func lockSessionUser(tx *gorm.DB, id uint) (*model.User, error) {
	if err := tx.Model(&model.User{}).Where("id = ?", id).
		UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
		return nil, err
	}
	var current model.User
	if err := tx.First(&current, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &current, nil
}

// Issue persists the session, login record and device ownership atomically.
func (us *UserService) Issue(ctx context.Context, u *model.User, llog *model.LoginLog) *model.UserToken {
	token := us.GenerateToken(u)
	if token == "" {
		us.logger.Error("Failed to generate user session token")
		return nil
	}
	ut := &model.UserToken{
		UserId:     u.Id,
		Token:      token,
		DeviceUuid: llog.Uuid,
		DeviceId:   llog.DeviceId,
		ExpiredAt:  us.UserTokenExpireTimestamp(),
	}
	setSessionToken(ut, token, us.sessions.signer)
	if !us.sessions.activeSession(ut, time.Now().Unix()) {
		us.logger.Error("Failed to initialize user session credentials")
		return nil
	}
	llog.UserId = u.Id
	if err := us.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockSessionUser(tx, u.Id)
		if err != nil {
			return err
		}
		if current.Password != u.Password || current.Username != u.Username || !us.CheckUserEnable(current) {
			return errCredentialsChanged
		}
		peer, err := (deviceIdentity{ut.DeviceId, ut.DeviceUuid}).lockPeer(tx)
		if err != nil {
			return err
		}
		if err := tx.Create(ut).Error; err != nil {
			return err
		}
		llog.UserTokenId = ut.Id
		if err := tx.Create(llog).Error; err != nil {
			return err
		}
		return us.sessions.reconcileDeviceOwner(tx, peer)
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted}); err != nil {
		if !errors.Is(err, errCredentialsChanged) {
			us.logger.WithError(err).Error("Failed to persist user session")
		}
		return nil
	}
	return ut
}

// Revoke revokes the token and reconciles any session-owned device.
func (us *UserService) Revoke(u *model.User, token string) error {
	return us.sessions.revokeDeviceSessions(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("user_id = ? AND token_digest = ?", u.Id, tokenDigest(token))
	})
}

// ChangePassword rotates the password and revokes its existing sessions atomically.
func (us *UserService) ChangePassword(u *model.User, password string) error {
	hash, err := utils.EncryptPassword(password)
	if err != nil {
		return err
	}
	err = us.db.Transaction(func(tx *gorm.DB) error {
		current, err := lockSessionUser(tx, u.Id)
		if err != nil {
			return err
		}
		if current.Password != u.Password {
			return errCredentialsChanged
		}
		if err := tx.Model(current).Update("password", hash).Error; err != nil {
			return err
		}
		var tokens []model.UserToken
		if err := tx.Select("id", "device_id", "device_uuid").Where("user_id = ?", u.Id).Find(&tokens).Error; err != nil {
			return err
		}
		return us.sessions.revokeSelectedSessions(tx, tokens)
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err == nil {
		u.Password = hash
	}
	return err
}

// UserTokenExpireTimestamp 生成用户token过期时间
func (us *UserService) UserTokenExpireTimestamp() int64 {
	return time.Now().Add(us.userTokenDuration()).Unix()
}

func (us *UserService) userTokenDuration() time.Duration {
	if us.cfg.App.TokenExpire == 0 {
		return 7 * 24 * time.Hour
	}
	return us.cfg.App.TokenExpire
}

func (us *UserService) refreshAccessToken(ctx context.Context, ut *model.UserToken) {
	now := time.Now().Unix()
	if !us.sessions.activeSession(ut, now) {
		return
	}
	expiresAt := us.UserTokenExpireTimestamp()
	if ut.JWTExpiresAt > 0 {
		expiresAt = min(expiresAt, ut.JWTExpiresAt)
	}
	if expiresAt <= ut.ExpiredAt {
		return
	}
	result := us.db.WithContext(ctx).Model(ut).Where("expired_at >= ? AND expired_at < ?", now, expiresAt).Update("expired_at", expiresAt)
	if result.Error == nil && result.RowsAffected == 1 {
		ut.ExpiredAt = expiresAt
	}
}

func (us *UserService) RefreshIfDue(ctx context.Context, ut *model.UserToken) {
	if ut.ExpiredAt-time.Now().Unix() < int64(us.userTokenDuration()/(3*time.Second)) {
		us.refreshAccessToken(ctx, ut)
	}
}
