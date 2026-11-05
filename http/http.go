package http

import (
	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/global"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	"github.com/lejianwen/rustdesk-api/v2/http/router"
	"github.com/sirupsen/logrus"
	"net/http"
	"strings"
)

func ApiInit() {
	Run(newRouter(), global.Config.Gin.ApiAddr)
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
	g.Use(middleware.Logger(), gin.Recovery())
	router.WebInit(g)
	router.Init(g)
	router.ApiInit(g)
	return g
}
