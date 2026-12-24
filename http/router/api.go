package router

import (
	"net/http"

	"github.com/gin-gonic/gin"
	_ "github.com/lejianwen/rustdesk-api/v2/docs/api"
	"github.com/lejianwen/rustdesk-api/v2/http/controller/api"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func (r Routes) ApiInit(g *gin.Engine) {

	//swagger
	if r.Config.App.ShowSwagger == 1 {
		g.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler, ginSwagger.InstanceName("api")))
	}
	// 加载 HTML 模板
	g.LoadHTMLGlob("resources/templates/*")

	frg := g.Group("/api")

	{
		i := &api.Index{
			PeerService: r.Services.PeerService,
			Logger:      r.Logger,
			AppService:  r.Services.AppService,
		}
		frg.GET("/", i.Index)
		frg.GET("/version", i.Version)

		frg.POST("/heartbeat", i.Heartbeat)
	}

	{
		l := r.apiLogin()
		// 如果返回oidc则可以通过oidc登录
		frg.GET("/login-options", l.LoginOptions)
		frg.POST("/login", l.Login)

	}

	{
		o := &api.Oauth{
			OauthService: r.Services.OauthService,
			UserService:  r.Services.UserService,
			Localizer:    r.Localizer,
		}
		// [method:POST] [uri:/api/oidc/auth]
		frg.POST("/oidc/auth", o.OidcAuth)
		// [method:GET] [uri:/api/oidc/auth-query?code=abc&id=xxxxx&uuid=xxxxx]
		frg.GET("/oidc/auth-query", o.OidcAuthQuery)
		//api/oauth/callback
		frg.GET("/oauth/callback", o.OauthCallback)
		frg.GET("/oauth/login", o.OauthCallback)
		frg.GET("/oauth/msg", o.Message)

		frg.GET("/oidc/callback", o.OauthCallback)
		frg.GET("/oidc/login", o.OauthCallback)
		frg.GET("/oidc/msg", o.Message)
	}
	{
		pe := &api.Peer{PeerService: r.Services.PeerService, AppService: r.Services.AppService}
		//提交系统信息
		frg.POST("/sysinfo", pe.SysInfo)
		frg.POST("/sysinfo_ver", pe.SysInfoVer)
	}

	if r.Config.App.WebClient == 1 {
		r.WebClientRoutes(frg)
	}

	{
		au := &api.Audit{AuditService: r.Services.AuditService, Logger: r.Logger}
		audit := frg.Group("/audit").Use(middleware.AuditIngest(r.Config.App.AuditAllowedSources))
		audit.POST("/conn", au.AuditConn)
		audit.POST("/file", au.AuditFile)
	}

	frg.Use(middleware.RustAuth(r.Services.UserService))
	{
		u := &api.User{}
		frg.GET("/user/info", u.Info)
		frg.POST("/currentUser", u.Info)
	}
	{
		l := r.apiLogin()
		frg.POST("/logout", l.Logout)
	}
	{
		gr := &api.Group{
			GroupService: r.Services.GroupService,
			UserService:  r.Services.UserService,
			PeerService:  r.Services.PeerService,
		}
		frg.GET("/users", gr.Users)
		frg.GET("/peers", gr.Peers)
		// /api/device-group/accessible?current=1&pageSize=100
		frg.GET("/device-group/accessible", gr.Device)
	}

	{
		ab := r.apiAb()
		//获取地址
		frg.GET("/ab", ab.Ab)
		//更新地址
		frg.POST("/ab", ab.UpAb)
	}

	r.PersonalRoutes(frg)
	//访问静态文件
	g.StaticFS("/upload", http.Dir(r.Config.Gin.ResourcesPath+"/public/upload"))
}

func (r Routes) PersonalRoutes(frg *gin.RouterGroup) {
	{
		ab := r.apiAb()
		frg.POST("/ab/personal", ab.Personal)
		//[method:POST] [uri:/api/ab/settings] Request
		frg.POST("/ab/settings", ab.Settings)
		// [method:POST] [uri:/api/ab/shared/profiles?current=1&pageSize=100]
		frg.POST("/ab/shared/profiles", ab.SharedProfiles)
		//[method:POST] [uri:/api/ab/peers?current=1&pageSize=100&ab=1]
		frg.POST("/ab/peers", ab.Peers)
		// [method:POST] [uri:/api/ab/tags/1]
		frg.POST("/ab/tags/:guid", ab.PTags)
		//[method:POST] api/ab/peer/add/1
		frg.POST("/ab/peer/add/:guid", ab.PeerAdd)
		//[method:DELETE] [uri:/api/ab/peer/1]
		frg.DELETE("/ab/peer/:guid", ab.PeerDel)
		//[method:PUT] [uri:/api/ab/peer/update/1]
		frg.PUT("/ab/peer/update/:guid", ab.PeerUpdate)
		//[method:POST] [uri:/api/ab/tag/add/1]
		frg.POST("/ab/tag/add/:guid", ab.TagAdd)
		//[method:PUT] [uri:/api/ab/tag/rename/1]
		frg.PUT("/ab/tag/rename/:guid", ab.TagRename)
		//[method:PUT] [uri:/api/ab/tag/update/1]
		frg.PUT("/ab/tag/update/:guid", ab.TagUpdate)
		//[method:DELETE] [uri:/api/ab/tag/1]
		frg.DELETE("/ab/tag/:guid", ab.TagDel)

	}

}

func (r Routes) WebClientRoutes(frg *gin.RouterGroup) {
	w := &api.WebClient{AddressBookService: r.Services.AddressBookService, Config: &r.Config}
	{
		frg.POST("/shared-peer", w.SharedPeer)
	}
	{
		frg.POST("/server-config", middleware.RustAuth(r.Services.UserService), w.ServerConfig)
		frg.POST("/server-config-v2", middleware.RustAuth(r.Services.UserService), w.ServerConfigV2)
	}

}

func (r Routes) apiAb() *api.Ab {
	return &api.Ab{AddressBookService: r.Services.AddressBookService, Config: &r.Config}
}

func (r Routes) apiLogin() *api.Login {
	return &api.Login{
		Config:       &r.Config,
		OauthService: r.Services.OauthService,
		Password:     r.passwordLogin(),
	}
}
