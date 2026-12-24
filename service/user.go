package service

import (
	"context"
	"errors"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/lib/lock"
	log "github.com/sirupsen/logrus"
	"math/rand"
	"strconv"
	"strings"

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

type UserFilter struct {
	Username string
	GroupID  *uint
}

func (us *UserService) List(ctx context.Context, page, size uint, filter UserFilter) (*model.UserList, error) {
	res := &model.UserList{}
	q := us.db.WithContext(ctx).Model(&model.User{})
	if filter.Username != "" {
		q = q.Where("username LIKE ?", "%"+filter.Username+"%")
	}
	if filter.GroupID != nil {
		q = q.Where("group_id = ?", *filter.GroupID)
	}
	var err error
	res.Pagination, err = readPage(q, page, size, &res.Users)

	return res, err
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

func (us *UserService) TokenList(ctx context.Context, page, size uint, userID int) (*model.UserTokenList, error) {
	res := &model.UserTokenList{}
	q := us.db.WithContext(ctx).Model(&model.UserToken{})
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	q = q.Order("id DESC").Omit("JWTProof", "LegacyToken", "JWTExpiresAt")
	var err error
	res.Pagination, err = readPage(q, page, size, &res.UserTokens)
	if err != nil {
		return nil, err
	}
	for i := range res.UserTokens {
		session := &res.UserTokens[i]
		session.TokenPreview = "************"
		if len(session.TokenDigest) >= 8 {
			session.TokenPreview = session.TokenDigest[:4] + "****" + session.TokenDigest[4:8]
		}
		session.TokenDigest = ""
	}

	return res, err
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
