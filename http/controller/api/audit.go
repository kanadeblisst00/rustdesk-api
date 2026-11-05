package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/lejianwen/rustdesk-api/v2/global"
	request "github.com/lejianwen/rustdesk-api/v2/http/request/api"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
)

type Audit struct {
}

// AuditConn
// @Tags 审计
// @Summary 审计连接
// @Description 审计连接
// @Accept  json
// @Produce  json
// @Param body body request.AuditConnForm true "审计连接"
// @Success 200 {string} string ""
// @Failure 500 {object} response.Response
// @Router /audit/conn [post]
func (a *Audit) AuditConn(c *gin.Context) {
	af := &request.AuditConnForm{}
	if !bindAudit(c, af) {
		return
	}
	if strings.TrimSpace(af.Id) == "" || af.ConnId <= 0 {
		response.Error(c, response.TranslateMsg(c, "ParamsError"))
		return
	}

	audit := service.AllService.AuditService
	ac := af.ToAuditConn()
	var err error
	switch af.Action {
	case model.AuditActionNew:
		err = audit.CreateAuditConn(ac)
	case model.AuditActionClose:
		err = audit.UpdateReportedConn(ac, &model.AuditConn{CloseTime: time.Now().Unix()})
	case "":
		err = audit.UpdateReportedConn(ac, &model.AuditConn{
			FromPeer: ac.FromPeer, FromName: ac.FromName, SessionId: ac.SessionId, Type: ac.Type,
		})
	default:
		response.Error(c, response.TranslateMsg(c, "ParamsError"))
		return
	}
	respondAudit(c, err)
}

// AuditFile
// @Tags 审计
// @Summary 审计文件
// @Description 审计文件
// @Accept  json
// @Produce  json
// @Param body body request.AuditFileForm true "审计文件"
// @Success 200 {string} string ""
// @Failure 500 {object} response.Response
// @Router /audit/file [post]
func (a *Audit) AuditFile(c *gin.Context) {
	aff := &request.AuditFileForm{}
	if !bindAudit(c, aff) {
		return
	}
	af, err := aff.ToAuditFile()
	if err != nil || strings.TrimSpace(aff.Id) == "" {
		response.Error(c, response.TranslateMsg(c, "ParamsError"))
		return
	}
	respondAudit(c, service.AllService.AuditService.CreateAuditFile(af))
}

func bindAudit(c *gin.Context, form any) bool {
	if err := c.ShouldBindBodyWith(form, binding.JSON); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, response.ErrorResponse{Error: "Audit payload too large"})
			return false
		}
		response.Error(c, response.TranslateMsg(c, "ParamsError"))
		return false
	}
	return true
}

func respondAudit(c *gin.Context, err error) {
	if err != nil {
		global.Logger.WithError(err).Error("Failed to persist RustDesk audit")
		c.JSON(http.StatusInternalServerError, response.ErrorResponse{Error: response.TranslateMsg(c, "SystemError")})
		return
	}
	c.Status(http.StatusOK)
}
