package controller

import (
	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/model"
)

func CurrentUser(c *gin.Context) *model.User {
	value, _ := c.Get("curUser")
	user, _ := value.(*model.User)
	return user
}
