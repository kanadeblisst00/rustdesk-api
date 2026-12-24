package router

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/http/controller"
	"github.com/lejianwen/rustdesk-api/v2/http/controller/web"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
)

type Routes struct{ *app.Runtime }

func (r Routes) WebInit(g *gin.Engine) {
	i := &web.Index{Config: &r.Config}
	g.GET("/", i.Index)

	if r.Config.App.WebClient == 1 {
		g.GET("/webclient-config/index.js", i.ConfigJs)
		g.StaticFS(controller.WebClientPath, http.Dir(r.Config.Gin.ResourcesPath+"/web"))
		g.StaticFS(controller.WebClientV2Path, http.Dir(r.Config.Gin.ResourcesPath+"/web2"))
	}
	g.StaticFS("/_admin", http.Dir(r.Config.Gin.ResourcesPath+"/admin"))
}
