package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/service"
)

func RustAuth(users *service.UserService) gin.HandlerFunc {
	return func(c *gin.Context) {
		scheme, token, hasSeparator := strings.Cut(c.GetHeader("Authorization"), " ")
		token = strings.TrimLeft(token, " ")
		if !hasSeparator || !strings.EqualFold(scheme, "Bearer") || authenticate(c, users, token) != nil {
			unauthorized(c)
			return
		}
		c.Next()
	}
}
