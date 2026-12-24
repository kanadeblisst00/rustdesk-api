package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/http/request/api"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	apiResp "github.com/lejianwen/rustdesk-api/v2/http/response/api"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/lejianwen/rustdesk-api/v2/utils"
	"github.com/nicksnyder/go-i18n/v2/i18n"
)

type Oauth struct {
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
	err := c.ShouldBindJSON(f)
	if err != nil {
		response.Error(c, response.TranslateMsg(c, "ParamsError")+err.Error())
		return
	}

	oauthService := service.AllService.OauthService

	err, state, verifier, nonce, url := oauthService.BeginAuth(f.Op)
	if err != nil {
		response.Error(c, response.TranslateMsg(c, err.Error()))
		return
	}

	service.AllService.OauthService.SetOauthCache(state, &service.OauthCacheItem{
		Action:     service.OauthActionTypeLogin,
		Id:         f.Id,
		Op:         f.Op,
		Uuid:       f.Uuid,
		DeviceName: f.DeviceInfo.Name,
		DeviceOs:   f.DeviceInfo.Os,
		DeviceType: f.DeviceInfo.Type,
		Verifier:   verifier,
		Nonce:      nonce,
	}, 5*60)
	//fmt.Println("code url", code, url)
	c.JSON(http.StatusOK, gin.H{
		"code": state,
		"url":  url,
	})
}

func (o *Oauth) OidcAuthQueryPre(c *gin.Context, webAdmin bool) (*model.User, *model.UserToken) {
	c.Header("Cache-Control", "no-store")
	var u *model.User
	var ut *model.UserToken
	q := &api.OidcAuthQuery{}

	// 解析查询参数并处理错误
	if err := c.ShouldBindQuery(q); err != nil {
		response.Error(c, response.TranslateMsg(c, "ParamsError")+": "+err.Error())
		return nil, nil
	}

	// 获取 OAuth 缓存
	oauthService := service.AllService.OauthService
	v, unlock := oauthService.LockOauthCache(q.Code)
	if v == nil {
		response.Error(c, response.TranslateMsg(c, "OauthExpired"))
		return nil, nil
	}

	defer unlock()
	if v.Action != service.OauthActionTypeLogin || v.WebAdmin != webAdmin ||
		(v.Op == model.OauthTypeWebauth && !global.Config.App.WebSso) ||
		(!webAdmin && ((v.Id != "" && v.Id != q.Id) || (v.Uuid != "" && v.Uuid != q.Uuid))) {
		response.Error(c, response.TranslateMsg(c, "NoAccess"))
		return nil, nil
	}

	// 如果 UserId 为 0，说明还在授权中
	if v.UserId == 0 {
		//fix: 1.4.2 webclient oidc
		c.JSON(http.StatusOK, gin.H{"message": "Authorization in progress, please login and bind", "error": "No authed oidc is found"})
		return nil, nil
	}

	// 获取用户信息
	u = service.AllService.UserService.InfoById(v.UserId)
	if u.Id == 0 || !service.AllService.UserService.CheckUserEnable(u) {
		oauthService.DeleteOauthCache(q.Code)
		response.Error(c, response.TranslateMsg(c, "NoAccess"))
		return nil, nil
	}

	// Consume the code before issuing a session.
	oauthService.DeleteOauthCache(q.Code)

	// 创建登录日志并生成用户令牌
	ut = service.AllService.UserService.Login(u, &model.LoginLog{
		UserId:   u.Id,
		Client:   v.DeviceType,
		DeviceId: v.Id,
		Uuid:     v.Uuid,
		Ip:       c.ClientIP(),
		Type:     model.LoginLogTypeOauth,
		Platform: v.DeviceOs,
	})

	if ut == nil {
		response.Error(c, response.TranslateMsg(c, "SystemError"))
		return nil, nil
	}

	// 返回用户令牌
	return u, ut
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
	u, ut := o.OidcAuthQueryPre(c, false)
	if u == nil || ut == nil {
		return
	}
	c.JSON(http.StatusOK, apiResp.LoginRes{
		AccessToken: ut.Token,
		Type:        "access_token",
		User:        *(&apiResp.UserPayload{}).FromUser(u),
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
		c.HTML(http.StatusOK, "oauth_fail.html", gin.H{
			"message":     "ParamIsEmpty",
			"sub_message": "state",
		})
		return
	}
	cacheKey := state
	oauthService := service.AllService.OauthService
	// Read a snapshot before calling the provider. Recheck the live code before
	// applying the identity, since the exchange can outlast its lifetime.
	snapshot := oauthService.GetOauthCache(cacheKey)
	if snapshot == nil || snapshot.Op == model.OauthTypeWebauth || snapshot.OpenId != "" ||
		(snapshot.Action == service.OauthActionTypeLogin && snapshot.UserId != 0) {
		c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "OauthExpired"})
		return
	}

	err, oauthUser := oauthService.Callback(c.Query("code"), snapshot.Verifier, snapshot.Op, snapshot.Nonce)
	if err != nil || oauthUser == nil || oauthUser.OpenId == "" {
		c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "OauthFailed"})
		return
	}

	oauthCache, unlock := oauthService.LockOauthCache(cacheKey)
	if oauthCache == nil {
		c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "OauthExpired"})
		return
	}
	defer unlock()
	if oauthCache.OpenId != "" || (oauthCache.Action == service.OauthActionTypeLogin && oauthCache.UserId != 0) {
		c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "OauthHasBeenSuccess"})
		return
	}

	users := service.AllService.UserService
	op := oauthCache.Op
	switch oauthCache.Action {
	case service.OauthActionTypeBind:
		user := users.InfoById(oauthCache.UserId)
		if user.Id == 0 || !users.CheckUserEnable(user) {
			c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "NoAccess"})
			return
		}
		if err := oauthService.BindOauthUser(user.Id, oauthUser, op); err != nil {
			c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "BindFail"})
			return
		}
		oauthService.DeleteOauthCache(cacheKey)
		c.HTML(http.StatusOK, "oauth_success.html", gin.H{"message": "BindSuccess"})
	case service.OauthActionTypeLogin:
		user := users.InfoByOauthId(op, oauthUser.OpenId)
		if user == nil {
			provider := oauthService.InfoByOp(op)
			if provider.Id == 0 {
				c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "OauthFailed"})
				return
			}
			if provider.AutoRegister != nil && *provider.AutoRegister {
				err, user = users.RegisterByOauth(oauthUser, op)
				if err != nil && !errors.Is(err, service.ErrOauthAccountLinkRequired) {
					c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "OauthFailed"})
					return
				}
			}
			if user == nil {
				oauthCache.UpdateFromOauthUser(oauthUser)
				c.Redirect(http.StatusFound, "/_admin/#/oauth/bind/"+cacheKey)
				return
			}
		}
		if !users.CheckUserEnable(user) {
			c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "NoAccess"})
			return
		}
		oauthCache.UserId = user.Id
		if oauthCache.WebAdmin {
			c.Redirect(http.StatusFound, "/_admin/#/")
			return
		}
		c.HTML(http.StatusOK, "oauth_success.html", gin.H{"message": "OauthSuccess"})
	default:
		c.HTML(http.StatusOK, "oauth_fail.html", gin.H{"message": "ParamsError"})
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
	localizer := global.Localizer(mp.Lang)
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
