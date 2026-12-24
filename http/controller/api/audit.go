package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	request "github.com/lejianwen/rustdesk-api/v2/http/request/api"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/sirupsen/logrus"
)

type Audit struct {
	AuditService *service.AuditService
	Logger       *logrus.Logger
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
	body, ok := bindAudit(c, af)
	if !ok {
		return
	}
	if strings.TrimSpace(af.Id) == "" || af.ConnId <= 0 {
		response.Error(c, response.TranslateMsg(c, "ParamsError"))
		return
	}

	switch af.Action {
	case model.AuditActionNew, model.AuditActionClose, "":
		a.respondAudit(c, a.AuditService.RecordAuditConn(af.ToAuditConn(), af.Nonce, body))
	default:
		response.Error(c, response.TranslateMsg(c, "ParamsError"))
	}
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
	body, ok := bindAudit(c, aff)
	if !ok {
		return
	}
	af, err := aff.ToAuditFile()
	if err != nil || strings.TrimSpace(aff.Id) == "" {
		response.Error(c, response.TranslateMsg(c, "ParamsError"))
		return
	}
	a.respondAudit(c, a.AuditService.RecordAuditFile(af, aff.Nonce, body))
}

func bindAudit(c *gin.Context, form any) ([]byte, bool) {
	body, err := io.ReadAll(c.Request.Body)
	if err == nil {
		err = binding.JSON.BindBody(body, form)
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, response.ErrorResponse{Error: "Audit payload too large"})
			return nil, false
		}
		response.Error(c, response.TranslateMsg(c, "ParamsError"))
		return nil, false
	}
	return body, true
}

func (a *Audit) respondAudit(c *gin.Context, err error) {
	if errors.Is(err, service.ErrAuditNonceConflict) {
		c.JSON(http.StatusConflict, response.ErrorResponse{Error: service.ErrAuditNonceConflict.Error()})
		return
	}
	if err != nil {
		a.Logger.WithError(err).Error("Failed to persist RustDesk audit")
		c.JSON(http.StatusInternalServerError, response.ErrorResponse{Error: response.TranslateMsg(c, "SystemError")})
		return
	}
	c.Status(http.StatusOK)
}
