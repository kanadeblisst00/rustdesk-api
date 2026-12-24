package admin

import (
	"errors"
	"github.com/lejianwen/rustdesk-api/v2/http/controller"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"gorm.io/gorm"
)

func respondMutation(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		response.Fail(c, 101, response.TranslateMsg(c, "ItemNotFound"))
		return
	}
	if err != nil {
		response.Fail(c, 101, response.TranslateMsg(c, "OperationFailed"))
		return
	}
	response.Success(c, nil)
}

func respondList(c *gin.Context, result any, err error) {
	if err != nil {
		response.Fail(c, 101, response.TranslateMsg(c, "OperationFailed"))
		return
	}
	response.Success(c, result)
}

func personalScope(c *gin.Context) service.OwnerScope {
	return service.OwnedBy(controller.CurrentUser(c).Id)
}
func respondBook(c *gin.Context, err error) {
	if err != nil {
		response.Fail(c, 101, response.TranslateMsg(c, service.BookErrorKey(err)))
		return
	}
	response.Success(c, nil)
}
