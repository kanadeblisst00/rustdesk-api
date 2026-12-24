package admin

import (
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/http/controller"
	"github.com/lejianwen/rustdesk-api/v2/http/request/admin"
	apiReq "github.com/lejianwen/rustdesk-api/v2/http/request/api"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	adResp "github.com/lejianwen/rustdesk-api/v2/http/response/admin"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
)

type Login struct {
	Config       *config.Config
	OauthService *service.OauthService
	Password     controller.PasswordLogin
}

// Login 登录
// @Tags 登录
// @Summary 登录
// @Description 登录
// @Accept  json
// @Produce  json
// @Param body body admin.Login true "登录信息"
// @Success 200 {object} response.Response{data=adResp.LoginPayload}
// @Failure 500 {object} response.Response
// @Router /admin/login [post]
// @Security token
func (ct *Login) Login(c *gin.Context) {

	if ct.Config.App.DisablePwdLogin {
		response.Fail(c, 101, response.TranslateMsg(c, "PwdLoginDisabled"))
		return
	}

	ip := c.ClientIP()
	_, needCaptcha := ct.Password.Limiter.CheckSecurityStatus(ip)
	var f admin.Login
	if msg := ct.Password.Bind(c, &f); msg != "" {
		response.Fail(c, 101, msg)
		return
	}
	if needCaptcha && (f.CaptchaId == "" || f.Captcha == "" || !ct.Password.Limiter.VerifyCaptcha(f.CaptchaId, f.Captcha)) {
		response.Fail(c, 101, response.TranslateMsg(c, "CaptchaError"))
		return
	}
	login, err := ct.Password.SignIn(c, service.PasswordAttempt{
		Username: f.Username, Password: f.Password, Log: model.LoginLog{Client: model.LoginLogClientWebAdmin, Platform: f.Platform},
	})
	if err != nil {
		code := 101
		if errors.Is(err, service.ErrInvalidCredentials) {
			_, needCaptcha = ct.Password.Limiter.CheckSecurityStatus(ip)
		}
		if needCaptcha && (errors.Is(err, service.ErrInvalidCredentials) || errors.Is(err, service.ErrDisabledUser)) {
			code = 110
		}
		response.Fail(c, code, response.TranslateMsg(c, err.Error()))
		return
	}
	responseLoginSuccess(c, ct.Password.Users, login.User, login.Session.Token)
}

// Captcha 登录验证码
// @Tags 登录
// @Summary 登录验证码
// @Produce json
// @Success 200 {object} response.Response "需要验证码时 data.captcha 包含 id 和 b64，未要求验证码或被限制时 code 为 101"
// @Router /admin/captcha [get]
func (ct *Login) Captcha(c *gin.Context) {
	loginLimiter := ct.Password.Limiter
	clientIp := c.ClientIP()
	banned, needCaptcha := loginLimiter.CheckSecurityStatus(clientIp)
	if banned {
		response.Fail(c, 101, response.TranslateMsg(c, "LoginBanned"))
		return
	}
	if !needCaptcha {
		response.Fail(c, 101, response.TranslateMsg(c, "NoCaptchaRequired"))
		return
	}
	err, captcha := loginLimiter.RequireCaptcha()
	if err != nil {
		response.Fail(c, 101, response.TranslateMsg(c, "CaptchaError")+err.Error())
		return
	}
	err, b64 := loginLimiter.DrawCaptcha(captcha.Content)
	if err != nil {
		response.Fail(c, 101, response.TranslateMsg(c, "CaptchaError")+err.Error())
		return
	}
	response.Success(c, gin.H{
		"captcha": gin.H{
			"id":  captcha.Id,
			"b64": b64,
		},
	})
}

// Logout 登出
// @Tags 登录
// @Summary 登出
// @Description 登出
// @Accept  json
// @Produce  json
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /admin/logout [post]
func (ct *Login) Logout(c *gin.Context) {
	u := controller.CurrentUser(c)
	if err := ct.Password.Users.Revoke(u, c.GetString("token")); err != nil {
		ct.Password.Logger.WithError(err).Error("Failed to revoke admin session")
		response.Fail(c, 500, response.TranslateMsg(c, "OperationFailed"))
		return
	}
	response.Success(c, nil)
}

// LoginOptions
// @Tags 登录
// @Summary 登录选项
// @Description 登录选项
// @Accept  json
// @Produce  json
// @Success 200 {object} response.Response "data 包含 ops、register、need_captcha、disable_pwd 和 auto_oidc，登录受限时 code 为 101"
// @Router /admin/login-options [get]
func (ct *Login) LoginOptions(c *gin.Context) {
	loginLimiter := ct.Password.Limiter
	clientIp := c.ClientIP()
	banned, needCaptcha := loginLimiter.CheckSecurityStatus(clientIp)
	if banned {
		response.Fail(c, 101, response.TranslateMsg(c, "LoginBanned"))
		return
	}
	ops := ct.OauthService.GetOauthProviders()
	response.Success(c, gin.H{
		"ops":          ops,
		"register":     ct.Config.App.Register && !ct.Config.App.DisablePwdLogin,
		"need_captcha": needCaptcha,
		"disable_pwd":  ct.Config.App.DisablePwdLogin,
		"auto_oidc":    ct.Config.App.DisablePwdLogin && len(ops) == 1,
	})
}

// OidcAuth
// @Tags Oauth
// @Summary OidcAuth
// @Description OidcAuth
// @Accept  json
// @Produce  json
// @Router /admin/oidc/auth [post]
func (ct *Login) OidcAuth(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	f := &apiReq.OidcAuthRequest{}
	if err := c.ShouldBindJSON(f); err != nil {
		response.Fail(c, 101, response.TranslateMsg(c, "ParamsError")+err.Error())
		return
	}
	challenge, err := ct.OauthService.BeginLogin(service.LoginDevice{
		WebAdmin: true, Op: f.Op, Id: f.Id, Uuid: f.Uuid, DeviceOs: f.DeviceInfo.Os, DeviceType: model.LoginLogClientWebAdmin,
	})
	if err != nil {
		response.Error(c, response.TranslateMsg(c, err.Error()))
		return
	}
	response.Success(c, challenge)
}

// OidcAuthQuery
// @Tags Oauth
// @Summary OidcAuthQuery
// @Description OidcAuthQuery
// @Accept  json
// @Produce  json
// @Success 200 {object} response.Response{data=adResp.LoginPayload}
// @Failure 500 {object} response.Response
// @Router /admin/oidc/auth-query [get]
func (ct *Login) OidcAuthQuery(c *gin.Context) {
	result, ok := controller.PollLogin(c, ct.Password.Users, true)
	if !ok {
		return
	}
	responseLoginSuccess(c, ct.Password.Users, result.User, result.Session.Token)
}

func responseLoginSuccess(c *gin.Context, users *service.UserService, u *model.User, token string) {
	c.Header("Cache-Control", "no-store")
	lp := &adResp.LoginPayload{}
	lp.FromUser(u)
	lp.Token = token
	lp.RouteNames = users.RouteNames(u)
	response.Success(c, lp)
}
