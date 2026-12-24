package controller

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/request/api"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/service"
)

// Both clients use the same polling wire format until a session is issued.
func PollLogin(c *gin.Context, users *service.UserService, admin bool) (service.PollResult, bool) {
	c.Header("Cache-Control", "no-store")
	var q api.OidcAuthQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		response.Error(c, response.TranslateMsg(c, "ParamsError")+": "+err.Error())
		return service.PollResult{}, false
	}
	result, err := users.PollLogin(c.Request.Context(), service.LoginPoll{Code: q.Code, WebAdmin: admin, Id: q.Id, Uuid: q.Uuid, IP: c.ClientIP()})
	if err != nil {
		key := "SystemError"
		switch {
		case errors.Is(err, service.ErrLoginExpired):
			key = "OauthExpired"
		case errors.Is(err, service.ErrLoginScope), errors.Is(err, service.ErrAccountUnavailable):
			key = "NoAccess"
		}
		response.Error(c, response.TranslateMsg(c, key))
		return result, false
	}
	if result.Session == nil {
		c.JSON(http.StatusOK, gin.H{"message": "Authorization in progress, please login and bind", "error": "No authed oidc is found"})
		return result, false
	}
	return result, true
}
