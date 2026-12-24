package service

import (
	"context"
	cryptorand "crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	log "github.com/sirupsen/logrus"
	"math/rand"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"gorm.io/gorm"
)

type accountStore struct{ db *gorm.DB }

type UserService struct {
	*accountStore
	sessions *sessionStore
	cfg      *config.Config
	logger   *log.Logger
	lock     lock.Locker
	ldap     *LdapService
	oauth    *OauthService
}

// InfoById 根据用户id取用户信息
func (us *accountStore) InfoById(id uint) *model.User {
	u := &model.User{}
	us.db.Where("id = ?", id).First(u)
	return u
}

// InfoByUsername 根据用户名取用户信息
func (us *accountStore) InfoByUsername(un string) *model.User {
	u := &model.User{}
	us.db.Where("username = ?", un).First(u)
	return u
}

// InfoByUsernamePassword 根据用户名密码取用户信息
func (us *UserService) InfoByUsernamePassword(username, password string) *model.User {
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
	us.db.Where("username = ?", username).First(u)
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
		result := us.db.Model(&model.User{}).Where("id = ? AND password = ?", u.Id, u.Password).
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

// InfoByAccesstoken 根据accesstoken取用户信息
func (us *UserService) InfoByAccessToken(token string) (*model.User, *model.UserToken) {
	u := &model.User{}
	ut := &model.UserToken{}
	if token == "" {
		return u, ut
	}
	us.db.Where("token_digest = ?", tokenDigest(token)).First(ut)
	if ut.Id == 0 || !us.sessions.activeSession(ut, time.Now().Unix()) {
		return u, ut
	}
	us.db.Where("id = ?", ut.UserId).First(u)
	return u, ut
}

// GenerateToken 生成token
func (us *UserService) GenerateToken(u *model.User) string {
	if len(us.sessions.signer.Key) > 0 {
		return us.sessions.signer.GenerateToken(u.Id)
	}
	var token [32]byte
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

// Login 登录
func (us *UserService) Login(u *model.User, llog *model.LoginLog) *model.UserToken {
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
	if err := us.db.Transaction(func(tx *gorm.DB) error {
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

// CurUser 获取当前用户
func (us *UserService) CurUser(c *gin.Context) *model.User {
	user, _ := c.Get("curUser")
	u, ok := user.(*model.User)
	if !ok {
		return nil
	}
	return u
}

func (us *UserService) List(page, pageSize uint, where func(tx *gorm.DB)) (res *model.UserList) {
	res = &model.UserList{}
	page, pageSize = NormalizePagination(page, pageSize)
	res.Page = int64(page)
	res.PageSize = int64(pageSize)
	tx := us.db.Model(&model.User{})
	if where != nil {
		where(tx)
	}
	tx.Count(&res.Total)
	tx.Scopes(Paginate(page, pageSize))
	tx.Find(&res.Users)
	return
}

func (us *UserService) ListByIds(ids []uint) (res []*model.User) {
	us.db.Where("id in ?", ids).Find(&res)
	return res
}

// ListByGroupId 根据组id取用户列表
func (us *UserService) ListByGroupId(groupId, page, pageSize uint) (res *model.UserList) {
	res = us.List(page, pageSize, func(tx *gorm.DB) {
		tx.Where("group_id = ?", groupId)
	})
	return
}

// ListIdAndNameByGroupId 根据组id取用户id和用户名列表
func (us *UserService) ListIdAndNameByGroupId(groupId uint) (res []*model.User) {
	us.db.Model(&model.User{}).Where("group_id = ?", groupId).Select("id, username").Find(&res)
	return res
}

// CheckUserEnable 判断用户是否禁用
func (us *accountStore) CheckUserEnable(u *model.User) bool {
	return u.Status == model.COMMON_STATUS_ENABLE
}

// Create 创建
func (us *UserService) Create(u *model.User) error {
	// The initial username should be formatted, and the username should be unique
	if us.IsUsernameExists(u.Username) {
		return errors.New("UsernameExists")
	}
	u.Username = us.formatUsername(u.Username)
	var err error
	u.Password, err = utils.EncryptPassword(u.Password)
	if err != nil {
		return err
	}
	res := us.db.Create(u).Error
	return res
}

// Logout revokes the token and reconciles any session-owned device.
func (us *UserService) Logout(u *model.User, token string) error {
	return us.sessions.revokeDeviceSessions(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("user_id = ? AND token_digest = ?", u.Id, tokenDigest(token))
	})
}

// Delete 删除用户和oauth信息
func (us *UserService) Delete(u *model.User) error {
	userCount := us.getAdminUserCount()
	if userCount <= 1 && us.IsAdmin(u) {
		return errors.New("The last admin user cannot be deleted")
	}
	tx := us.db.Begin()
	// 删除用户
	if err := tx.Delete(u).Error; err != nil {
		tx.Rollback()
		return err
	}
	// 删除关联的 OAuth 信息
	if err := tx.Where("user_id = ?", u.Id).Delete(&model.UserThird{}).Error; err != nil {
		tx.Rollback()
		return err
	}
	//  删除关联的ab
	if err := tx.Where("user_id = ?", u.Id).Delete(&model.AddressBook{}).Error; err != nil {
		tx.Rollback()
		return err
	}
	//  删除关联的abc
	if err := tx.Where("user_id = ?", u.Id).Delete(&model.AddressBookCollection{}).Error; err != nil {
		tx.Rollback()
		return err
	}
	//  删除关联的abcr
	if err := tx.Where("user_id = ?", u.Id).Delete(&model.AddressBookCollectionRule{}).Error; err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Model(&model.Peer{}).Where("user_id = ?", u.Id).
		UpdateColumns(map[string]any{"user_id": 0, "session_bound": false}).Error; err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Where("user_id = ?", u.Id).Delete(&model.UserToken{}).Error; err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit().Error
}

// Update 更新
func (us *UserService) Update(u *model.User) error {
	if err := us.validateUpdate(u); err != nil {
		return err
	}
	// Profile sync and administrative edits must not rewrite a stale password hash.
	return us.db.Model(u).Omit("Password").Updates(u).Error
}

func (us *accountStore) validateUpdate(u *model.User) error {
	currentUser := us.InfoById(u.Id)
	// 如果当前用户是管理员并且 IsAdmin 不为空，进行检查
	if us.IsAdmin(currentUser) {
		adminCount := us.getAdminUserCount()
		// 如果这是唯一的管理员，确保不能禁用或取消管理员权限
		if adminCount <= 1 && (!us.IsAdmin(u) || u.Status == model.COMMON_STATUS_DISABLED) {
			return errors.New("The last admin user cannot be disabled or demoted")
		}
	}
	return nil
}

// UpdatePassword rotates the password and revokes its existing sessions atomically.
func (us *UserService) UpdatePassword(u *model.User, password string) error {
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

// IsAdmin 是否管理员
func (us *accountStore) IsAdmin(u *model.User) bool {
	return u != nil && *u.IsAdmin
}

// RouteNames
func (us *UserService) RouteNames(u *model.User) []string {
	if us.IsAdmin(u) {
		return model.AdminRouteNames
	}
	return model.UserRouteNames
}

// InfoByOauthId 根据oauth的name和openId取用户信息
func (us *UserService) InfoByOauthId(op string, openId string) *model.User {
	ut := us.oauth.UserThirdInfo(op, openId)
	if ut.Id == 0 {
		return nil
	}
	u := us.InfoById(ut.UserId)
	if u.Id == 0 {
		return nil
	}
	return u
}

var ErrOauthAccountLinkRequired = errors.New("existing account requires explicit OAuth binding")

// RegisterByOauth registers a new account. An email match cannot grant access
// to an existing local or LDAP account.
func (us *UserService) RegisterByOauth(oauthUser *model.OauthUser, op string) (error, *model.User) {
	if oauthUser.OpenId == "" {
		return errors.New("OauthRegisterFailed"), nil
	}
	us.lock.Lock("oauth-user-binding")
	defer us.lock.UnLock("oauth-user-binding")

	ut := us.oauth.UserThirdInfo(op, oauthUser.OpenId)
	if ut.Id != 0 {
		return nil, us.InfoById(ut.UserId)
	}
	err, oauthType := us.oauth.GetTypeByOp(op)
	if err != nil {
		return err, nil
	}

	email := strings.ToLower(strings.TrimSpace(oauthUser.Email))
	if email != "" {
		var count int64
		if err := us.db.Model(&model.User{}).Where("LOWER(email) = ?", email).Count(&count).Error; err != nil {
			return err, nil
		}
		if count > 0 {
			return ErrOauthAccountLinkRequired, nil
		}
		_, err := us.ldap.GetUserInfoByEmailLdap(email)
		switch {
		case err == nil:
			return ErrOauthAccountLinkRequired, nil
		case !errors.Is(err, ErrLdapNotEnabled) && !errors.Is(err, ErrLdapUserNotFound):
			return err, nil
		}
	}

	user := &model.User{
		Username: us.GenerateUsernameByOauth(us.formatUsername(oauthUser.Username)),
		GroupId:  1,
	}
	oauthUser.ToUser(user, false)
	user.Email = email
	err = us.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(user).Error; err != nil {
			return err
		}
		ut.FromOauthUser(user.Id, oauthUser, oauthType, op)
		return tx.Create(ut).Error
	})
	if err != nil {
		return err, nil
	}
	return nil, user
}

func (us *UserService) GenerateUsernameByOauth(name string) string {
	for us.IsUsernameExists(name) {
		name += strconv.Itoa(rand.Intn(10)) // Append a random digit (0-9)
	}
	return name
}

// UserThirdsByUserId
func (us *UserService) UserThirdsByUserId(userId uint) (res []*model.UserThird) {
	us.db.Where("user_id = ?", userId).Find(&res)
	return res
}

func (us *UserService) UserThirdInfo(userId uint, op string) *model.UserThird {
	ut := &model.UserThird{}
	us.db.Where("user_id = ? and op = ?", userId, op).First(ut)
	return ut
}

// IsPasswordEmptyById 根据用户id判断密码是否为空，主要用于第三方登录的自动注册
func (us *UserService) IsPasswordEmptyById(id uint) bool {
	u := &model.User{}
	if us.db.Where("id = ?", id).First(u).Error != nil {
		return false
	}
	return u.Password == ""
}

// IsPasswordEmptyByUser 判断密码是否为空，主要用于第三方登录的自动注册
func (us *UserService) IsPasswordEmptyByUser(u *model.User) bool {
	return us.IsPasswordEmptyById(u.Id)
}

// Register 注册, 如果用户名已存在则返回nil
func (us *UserService) Register(username string, email string, password string, status model.StatusCode) *model.User {
	u := &model.User{
		Username: username,
		Email:    email,
		Password: password,
		GroupId:  1,
		Status:   status,
	}
	err := us.Create(u)
	if err != nil {
		return nil
	}
	return u
}

func (us *UserService) TokenList(page uint, size uint, f func(tx *gorm.DB)) *model.UserTokenList {
	res := &model.UserTokenList{}
	page, size = NormalizePagination(page, size)
	res.Page = int64(page)
	res.PageSize = int64(size)
	tx := us.db.Model(&model.UserToken{})
	if f != nil {
		f(tx)
	}
	tx.Count(&res.Total)
	tx.Scopes(Paginate(page, size))
	tx.Find(&res.UserTokens)
	for i := range res.UserTokens {
		session := &res.UserTokens[i]
		session.TokenPreview = "************"
		if len(session.TokenDigest) >= 8 {
			session.TokenPreview = session.TokenDigest[:4] + "****" + session.TokenDigest[4:8]
		}
	}
	return res
}

func (us *UserService) TokenInfoById(id uint) *model.UserToken {
	ut := &model.UserToken{}
	us.db.Where("id = ?", id).First(ut)
	return ut
}

func (us *UserService) DeleteToken(l *model.UserToken) error {
	return us.sessions.revokeDeviceSessions(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("id = ?", l.Id)
	})
}

// Helper functions, used for formatting username
func (us *UserService) formatUsername(username string) string {
	username = strings.ReplaceAll(username, " ", "")
	username = strings.ToLower(username)
	return username
}

// helper functions, getAdminUserCount
func (us *accountStore) getAdminUserCount() int64 {
	var count int64
	us.db.Model(&model.User{}).Where("is_admin = ?", true).Count(&count)
	return count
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

func (us *UserService) RefreshAccessToken(ut *model.UserToken) {
	now := time.Now().Unix()
	if ut.LegacyToken || !us.sessions.activeSession(ut, now) {
		return
	}
	expiresAt := us.UserTokenExpireTimestamp()
	if ut.JWTExpiresAt > 0 {
		expiresAt = min(expiresAt, ut.JWTExpiresAt)
	}
	if expiresAt <= ut.ExpiredAt {
		return
	}
	result := us.db.Model(ut).Where("expired_at >= ? AND expired_at < ?", now, expiresAt).Update("expired_at", expiresAt)
	if result.Error == nil && result.RowsAffected == 1 {
		ut.ExpiredAt = expiresAt
	}
}

func (us *UserService) AutoRefreshAccessToken(ut *model.UserToken) {
	if ut.ExpiredAt-time.Now().Unix() < int64(us.userTokenDuration()/(3*time.Second)) {
		us.RefreshAccessToken(ut)
	}
}

func (us *UserService) BatchDeleteUserToken(ids []uint) error {
	return us.sessions.revokeDeviceSessions(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("id IN ?", ids)
	})
}

// IsUsernameExists 判断用户名是否存在, it will check the internal database and LDAP(if enabled)
func (us *UserService) IsUsernameExists(username string) bool {
	return us.IsUsernameExistsLocal(username) || us.ldap.IsUsernameExists(username)
}

func (us *UserService) IsUsernameExistsLocal(username string) bool {
	u := &model.User{}
	us.db.Where("username = ?", username).First(u)
	return u.Id != 0
}

type DirectoryUser struct {
	Id       uint   `json:"id"`
	GroupId  uint   `json:"group_id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

func (us *UserService) Directory(ctx context.Context, current *model.User) ([]DirectoryUser, error) {
	isAdmin := us.IsAdmin(current)
	directory := make([]DirectoryUser, 0)
	query := us.db.WithContext(ctx).Model(&model.User{}).Select("id", "group_id", "username", "nickname")
	if !isAdmin {
		if current.GroupId == 0 {
			query = query.Where("id = ?", current.Id)
		} else {
			query = query.Where("group_id = ?", current.GroupId)
		}
	}
	err := query.Order("id").Limit(9999).Find(&directory).Error
	return directory, err
}
