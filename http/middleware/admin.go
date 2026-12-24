package middleware

import (
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/service"
)

func BackendUserAuth(users *service.UserService) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := authenticate(c, users, c.GetHeader("api-token")); err != nil {
			if errors.Is(err, service.ErrDisabledUser) {
				unauthorized(c)
				return
			}
			response.Fail(c, 403, response.TranslateMsg(c, "NeedLogin"))
			c.Abort()
			return
		}
		c.Next()
	}
}

func authenticate(c *gin.Context, users *service.UserService, token string) error {
	ctx := c.Request.Context()
	auth, err := users.Authenticate(ctx, token)
	if err != nil {
		return err
	}
	c.Set("curUser", auth.User)
	c.Set("token", token)
	users.RefreshIfDue(ctx, auth.Session)
	return nil
}

func unauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(401, gin.H{"error": "Unauthorized"})
}
