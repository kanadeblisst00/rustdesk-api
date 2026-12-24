package http

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/http/router"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/sirupsen/logrus"
)

func ApiInit(rt *app.Runtime) error {
	gin.SetMode(rt.Config.Gin.Mode)
	handler := newRouter(rt)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go pruneAuditReceipts(ctx, rt.Services.AuditService, rt.Logger)
	err := Run(handler, rt.Config.Gin)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func pruneAuditReceipts(ctx context.Context, audit *service.AuditService, logger *logrus.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := audit.PruneAuditReceipts(runCtx, now.Add(-24*time.Hour))
			cancel()
			if err != nil && ctx.Err() == nil {
				logger.WithError(err).Warn("Failed to prune audit receipts")
			}
		}
	}
}

func newRouter(rt *app.Runtime) *gin.Engine {
	g := gin.New()

	var trustedProxies []string
	if proxies := strings.TrimSpace(rt.Config.Gin.TrustProxy); proxies != "" {
		trustedProxies = strings.Split(proxies, ",")
		for i, proxy := range trustedProxies {
			trustedProxies[i] = strings.TrimSpace(proxy)
		}
	}
	if err := g.SetTrustedProxies(trustedProxies); err != nil {
		panic(err)
	}

	recovery := gin.Recovery()
	if rt.Config.Gin.Mode == gin.ReleaseMode && rt.Logger != nil {
		recovery = gin.RecoveryWithWriter(rt.Logger.WriterLevel(logrus.ErrorLevel))
	}
	g.NoRoute(func(c *gin.Context) {
		c.String(http.StatusNotFound, "404 not found")
	})
	g.Use(middleware.Logger(rt.Logger), recovery, response.Localize(rt.Localizer, rt.Logger), middleware.BodyLimit(rt.Config.Gin.BodyLimit()))
	routes := router.Routes{Runtime: rt}
	routes.WebInit(g)
	routes.Init(g)
	routes.ApiInit(g)
	return g
}
