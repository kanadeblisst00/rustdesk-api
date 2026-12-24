package service

import (
	"context"
	"errors"

	"github.com/lejianwen/rustdesk-api/v2/model"
)

type LoginDevice struct {
	WebAdmin                                       bool
	Op, Id, Uuid, DeviceName, DeviceOs, DeviceType string
}

type LoginChallenge struct {
	Code string `json:"code"`
	URL  string `json:"url"`
}

func (os *OauthService) BeginLogin(device LoginDevice) (LoginChallenge, error) {
	err, state, verifier, nonce, url := os.BeginAuth(device.Op)
	if err != nil {
		return LoginChallenge{}, err
	}
	os.SetOauthCache(state, &OauthCacheItem{
		Action: OauthActionTypeLogin, WebAdmin: device.WebAdmin, Op: device.Op,
		Id: device.Id, Uuid: device.Uuid, DeviceName: device.DeviceName, DeviceOs: device.DeviceOs, DeviceType: device.DeviceType,
		Verifier: verifier, Nonce: nonce,
	}, 5*60)
	return LoginChallenge{Code: state, URL: url}, nil
}

type LoginPoll struct {
	WebAdmin           bool
	Code, Id, Uuid, IP string
}

// A nil session and nil error mean authorization is still pending.
type PollResult struct {
	User    *model.User
	Session *model.UserToken
}

var (
	ErrLoginExpired       = errors.New("OauthExpired")
	ErrLoginScope         = errors.New("authorization scope mismatch")
	ErrAccountUnavailable = errors.New("NoAccess")
	ErrSessionIssue       = errors.New("SystemError")
)

func (us *UserService) PollLogin(ctx context.Context, q LoginPoll) (PollResult, error) {
	v, unlock := us.oauth.LockOauthCache(q.Code)
	if v == nil {
		return PollResult{}, ErrLoginExpired
	}
	defer unlock()
	if v.Action != OauthActionTypeLogin || v.WebAdmin != q.WebAdmin ||
		(v.Op == model.OauthTypeWebauth && !us.cfg.App.WebSso) ||
		(!q.WebAdmin && ((v.Id != "" && v.Id != q.Id) || (v.Uuid != "" && v.Uuid != q.Uuid))) {
		return PollResult{}, ErrLoginScope
	}
	if v.UserId == 0 {
		return PollResult{}, nil
	}
	u := us.InfoById(v.UserId)
	// Consume even on a disabled account or a failed transaction.
	us.oauth.DeleteOauthCache(q.Code)
	if u.Id == 0 || !us.CheckUserEnable(u) {
		return PollResult{}, ErrAccountUnavailable
	}
	session := us.Issue(ctx, u, &model.LoginLog{UserId: u.Id, Client: v.DeviceType, DeviceId: v.Id, Uuid: v.Uuid, Ip: q.IP, Type: model.LoginLogTypeOauth, Platform: v.DeviceOs})
	if session == nil {
		return PollResult{}, ErrSessionIssue
	}
	return PollResult{User: u, Session: session}, nil
}

type CallbackOutcome int

const (
	CallbackAuthorized CallbackOutcome = iota + 1
	CallbackAdmin
	CallbackNeedsBinding
	CallbackBound
)

func (item *OauthCacheItem) completed() bool {
	return item.OpenId != "" || (item.Action == OauthActionTypeLogin && item.UserId != 0)
}

func (us *UserService) CompleteCallback(state, code string) (CallbackOutcome, error) {
	snapshot := us.oauth.GetOauthCache(state)
	if snapshot == nil || snapshot.Op == model.OauthTypeWebauth || snapshot.completed() {
		return 0, ErrLoginExpired
	}
	// The provider exchange can outlast the code. Never hold its lock over I/O.
	err, identity := us.oauth.Callback(code, snapshot.Verifier, snapshot.Op, snapshot.Nonce)
	if err != nil || identity == nil || identity.OpenId == "" {
		return 0, errors.New("OauthFailed")
	}
	return us.applyIdentity(state, identity)
}

func (us *UserService) applyIdentity(state string, identity *model.OauthUser) (CallbackOutcome, error) {
	item, unlock := us.oauth.LockOauthCache(state)
	if item == nil {
		return 0, ErrLoginExpired
	}
	defer unlock()
	if item.completed() {
		return 0, errors.New("OauthHasBeenSuccess")
	}
	switch item.Action {
	case OauthActionTypeBind:
		user := us.InfoById(item.UserId)
		if user.Id == 0 || !us.CheckUserEnable(user) {
			return 0, ErrAccountUnavailable
		}
		if err := us.oauth.BindOauthUser(user.Id, identity, item.Op); err != nil {
			return 0, errors.New("BindFail")
		}
		us.oauth.DeleteOauthCache(state)
		return CallbackBound, nil
	case OauthActionTypeLogin:
		user := us.InfoByOauthId(item.Op, identity.OpenId)
		if user == nil {
			provider := us.oauth.InfoByOp(item.Op)
			if provider.Id == 0 {
				return 0, errors.New("OauthFailed")
			}
			if provider.AutoRegister != nil && *provider.AutoRegister {
				var err error
				err, user = us.RegisterByOauth(identity, item.Op)
				if err != nil && !errors.Is(err, ErrOauthAccountLinkRequired) {
					return 0, errors.New("OauthFailed")
				}
			}
			if user == nil {
				item.UpdateFromOauthUser(identity)
				return CallbackNeedsBinding, nil
			}
		}
		if !us.CheckUserEnable(user) {
			return 0, ErrAccountUnavailable
		}
		item.UserId = user.Id
		if item.WebAdmin {
			return CallbackAdmin, nil
		}
		return CallbackAuthorized, nil
	default:
		return 0, errors.New("ParamsError")
	}
}
