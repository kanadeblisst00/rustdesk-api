package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/controller"
	"github.com/lejianwen/rustdesk-api/v2/http/request/api"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	apiResp "github.com/lejianwen/rustdesk-api/v2/http/response/api"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/nicksnyder/go-i18n/v2/i18n"
)

type Oauth struct {
	OauthService *service.OauthService
	UserService  *service.UserService
	Localizer    app.Localizer
}

// OidcAuth
// @Tags Oauth
// @Summary OidcAuth
// @Description OidcAuth
// @Accept  json
// @Produce  json
// @Success 200 {object} apiResp.LoginRes
// @Failure 500 {object} response.ErrorResponse
// @Router /oidc/auth [post]
func (o *Oauth) OidcAuth(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	f := &api.OidcAuthRequest{}
	if err := c.ShouldBindJSON(f); err != nil {
		response.Error(c, response.TranslateMsg(c, "ParamsError")+err.Error())
		return
	}
	challenge, err := o.OauthService.BeginLogin(service.LoginDevice{
		WebAdmin: false, Op: f.Op, Id: f.Id, Uuid: f.Uuid, DeviceOs: f.DeviceInfo.Os, DeviceType: f.DeviceInfo.Type, DeviceName: f.DeviceInfo.Name,
	})
	if err != nil {
		response.Error(c, response.TranslateMsg(c, err.Error()))
		return
	}
	c.JSON(http.StatusOK, challenge)
}

// OidcAuthQuery
// @Tags Oauth
// @Summary OidcAuthQuery
// @Description OidcAuthQuery
// @Accept  json
// @Produce  json
// @Success 200 {object} apiResp.LoginRes
// @Failure 500 {object} response.ErrorResponse
// @Router /oidc/auth-query [get]
func (o *Oauth) OidcAuthQuery(c *gin.Context) {
	result, ok := controller.PollLogin(c, o.UserService, false)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, apiResp.LoginRes{
		AccessToken: result.Session.Token, Type: "access_token",
		User: *(&apiResp.UserPayload{}).FromUser(result.User),
	})
}

// OauthCallback 回调
// @Tags Oauth
// @Summary OauthCallback
// @Description OauthCallback
// @Accept  json
// @Produce  json
// @Success 200 {object} apiResp.LoginRes
// @Failure 500 {object} response.ErrorResponse
// @Router /oidc/callback [get]
// @Router /oidc/login [get]
// @Router /oauth/callback [get]
// @Router /oauth/login [get]
func (o *Oauth) OauthCallback(c *gin.Context) {
	state := c.Query("state")
	if state == "" {
		c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "ParamIsEmpty", "sub_message": "state"})
		return
	}
	outcome, err := o.UserService.CompleteCallback(state, c.Query("code"))
	if err != nil {
		c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": err.Error()})
		return
	}
	switch outcome {
	case service.CallbackNeedsBinding:
		c.Redirect(http.StatusFound, "/_admin/#/oauth/bind/"+state)
	case service.CallbackAdmin:
		c.Redirect(http.StatusFound, "/_admin/#/")
	case service.CallbackBound:
		c.HTML(http.StatusOK, "oauth_success.html", gin.H{"message": "BindSuccess"})
	case service.CallbackAuthorized:
		c.HTML(http.StatusOK, "oauth_success.html", gin.H{"message": "OauthSuccess"})
	}
}

type MessageParams struct {
	Lang  string `json:"lang" form:"lang"`
	Title string `json:"title" form:"title"`
	Msg   string `json:"msg" form:"msg"`
}

// @Tags Oauth
// @Summary 授权结果页本地化脚本
// @Param lang query string false "语言"
// @Param title query string false "标题标识"
// @Param msg query string false "消息标识"
// @Success 200 {string} string "JavaScript"
// @Router /oidc/msg [get]
// @Router /oauth/msg [get]
func (o *Oauth) Message(c *gin.Context) {
	mp := &MessageParams{}
	if err := c.ShouldBindQuery(mp); err != nil {
		return
	}
	localizer := o.Localizer(mp.Lang)
	res := ""
	if mp.Title != "" {
		title, err := localizer.LocalizeMessage(&i18n.Message{
			ID: mp.Title,
		})
		if err == nil {
			res = utils.StringConcat(";title='", title, "';")
		}

	}
	if mp.Msg != "" {
		msg, err := localizer.LocalizeMessage(&i18n.Message{
			ID: mp.Msg,
		})
		if err == nil {
			res = utils.StringConcat(res, "msg = '", msg, "';")
		}
	}

	//返回js内容
	c.Header("Content-Type", "application/javascript")
	c.String(http.StatusOK, res)
}
