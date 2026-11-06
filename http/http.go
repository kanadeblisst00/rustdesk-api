package http

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	"github.com/lejianwen/rustdesk-api/v2/http/router"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/sirupsen/logrus"
)

func ApiInit() error {
	handler := newRouter()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go pruneAuditReceipts(ctx)
	err := Run(handler, global.Config.Gin.ApiAddr)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func pruneAuditReceipts(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := service.AllService.AuditService.PruneAuditReceipts(runCtx, now.Add(-24*time.Hour))
			cancel()
			if err != nil && ctx.Err() == nil {
				global.Logger.WithError(err).Warn("Failed to prune audit receipts")
			}
		}
	}
}

func newRouter() *gin.Engine {
	gin.SetMode(global.Config.Gin.Mode)
	g := gin.New()

	var trustedProxies []string
	if proxies := strings.TrimSpace(global.Config.Gin.TrustProxy); proxies != "" {
		trustedProxies = strings.Split(proxies, ",")
		for i, proxy := range trustedProxies {
			trustedProxies[i] = strings.TrimSpace(proxy)
		}
	}
	if err := g.SetTrustedProxies(trustedProxies); err != nil {
		panic(err)
	}

	if global.Config.Gin.Mode == gin.ReleaseMode {
		//修改gin Recovery日志 输出为logger的输出点
		if global.Logger != nil {
			gin.DefaultErrorWriter = global.Logger.WriterLevel(logrus.ErrorLevel)
		}
	}
	g.NoRoute(func(c *gin.Context) {
		c.String(http.StatusNotFound, "404 not found")
	})
	g.Use(middleware.Logger(), gin.Recovery(), middleware.BodyLimit(global.Config.Gin.BodyLimit()))
	router.WebInit(g)
	router.Init(g)
	router.ApiInit(g)
	return g
}
