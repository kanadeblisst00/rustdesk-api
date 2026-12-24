package api

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/http/controller"
	"github.com/lejianwen/rustdesk-api/v2/http/request/api"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	apiResp "github.com/lejianwen/rustdesk-api/v2/http/response/api"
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
// @Param body body api.LoginForm true "登录表单"
// @Success 200 {object} apiResp.LoginRes
// @Failure 500 {object} response.ErrorResponse
// @Router /login [post]
func (l *Login) Login(c *gin.Context) {

	if l.Config.App.DisablePwdLogin {
		response.Error(c, response.TranslateMsg(c, "PwdLoginDisabled"))
		return
	}

	if banned, _ := l.Password.Limiter.CheckSecurityStatus(c.ClientIP()); banned {
		response.Error(c, response.TranslateMsg(c, "Banned"))
		return
	}
	var f api.LoginForm
	if msg := l.Password.Bind(c, &f); msg != "" {
		response.Error(c, msg)
		return
	}
	if c.GetHeader("referer") != "" {
		f.DeviceInfo.Type = model.LoginLogClientWeb
	}
	login, err := l.Password.SignIn(c, service.PasswordAttempt{
		Username: f.Username, Password: f.Password,
		Log: model.LoginLog{Client: f.DeviceInfo.Type, DeviceId: f.Id, Uuid: f.Uuid, Platform: f.DeviceInfo.Os},
	})
	if err != nil {
		response.Error(c, response.TranslateMsg(c, err.Error()))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, apiResp.LoginRes{
		AccessToken: login.Session.Token,
		Type:        "access_token",
		User:        *(&apiResp.UserPayload{}).FromUser(login.User),
	})
}

// LoginOptions
// @Tags 登录
// @Summary 登录选项
// @Description 登录选项
// @Accept  json
// @Produce  json
// @Success 200 {object} []string
// @Failure 500 {object} response.ErrorResponse
// @Router /login-options [get]
func (l *Login) LoginOptions(c *gin.Context) {
	ops := l.OauthService.GetOauthProviders()
	if l.Config.App.WebSso {
		ops = append(ops, model.OauthTypeWebauth)
	}
	var oidcItems []map[string]string
	for _, v := range ops {
		oidcItems = append(oidcItems, map[string]string{"name": v})
	}
	common, err := json.Marshal(oidcItems)
	if err != nil {
		response.Error(c, response.TranslateMsg(c, "SystemError")+err.Error())
		return
	}
	var res []string
	res = append(res, "common-oidc/"+string(common))
	for _, v := range ops {
		res = append(res, "oidc/"+v)
	}
	c.JSON(http.StatusOK, res)
}

// Logout
// @Tags 登录
// @Summary 登出
// @Description 登出
// @Accept  json
// @Produce  json
// @Success 200 {string} string
// @Failure 500 {object} response.ErrorResponse
// @Router /logout [post]
func (l *Login) Logout(c *gin.Context) {
	u := controller.CurrentUser(c)
	if err := l.Password.Users.Revoke(u, c.GetString("token")); err != nil {
		l.Password.Logger.WithError(err).Error("Failed to revoke RustDesk session")
		c.JSON(http.StatusInternalServerError, response.ErrorResponse{Error: response.TranslateMsg(c, "SystemError")})
		return
	}
	c.JSON(http.StatusOK, nil)
}
