package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	requstform "github.com/lejianwen/rustdesk-api/v2/http/request/api"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/sirupsen/logrus"
)

type Index struct {
	PeerService *service.PeerService
	Logger      *logrus.Logger
	AppService  *service.AppService
}

// Index 首页
// @Tags 首页
// @Summary 首页
// @Description 首页
// @Accept  json
// @Produce  json
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router / [get]
func (i *Index) Index(c *gin.Context) {
	response.Success(
		c,
		"Hello Gwen",
	)
}

// Heartbeat 心跳
// @Tags 首页
// @Summary 心跳
// @Description 心跳
// @Accept  json
// @Produce  json
// @Success 200 {object} nil
// @Failure 500 {object} response.Response
// @Router /heartbeat [post]
func (i *Index) Heartbeat(c *gin.Context) {
	info := &requstform.PeerInfoInHeartbeat{}
	err := c.ShouldBindJSON(info)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{})
		return
	}
	if info.Id == "" || info.Uuid == "" {
		c.JSON(http.StatusOK, gin.H{})
		return
	}
	peers := i.PeerService
	peer := peers.FindById(info.Id)
	if peer.RowId != 0 && peer.Id == info.Id && peer.Uuid == info.Uuid {
		now := time.Now().Unix()
		if now-peer.LastOnlineTime >= 30 {
			if err := peers.TouchReportedPeer(peer, c.ClientIP(), now); err != nil {
				i.Logger.WithError(err).Warn("Failed to update device heartbeat")
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{})
}

// Version 版本
// @Tags 首页
// @Summary 版本
// @Description 版本
// @Accept  json
// @Produce  json
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /version [get]
func (i *Index) Version(c *gin.Context) {
	//读取resources/version文件
	v := i.AppService.GetAppVersion()
	response.Success(
		c,
		v,
	)
}
