package router

import (
	"github.com/gin-gonic/gin"
	_ "github.com/lejianwen/rustdesk-api/v2/docs/admin"
	"github.com/lejianwen/rustdesk-api/v2/http/controller"
	"github.com/lejianwen/rustdesk-api/v2/http/controller/admin"
	"github.com/lejianwen/rustdesk-api/v2/http/middleware"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func (r Routes) Init(g *gin.Engine) {

	//swagger
	//g.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	if r.Config.App.ShowSwagger == 1 {
		g.GET("/admin/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler, ginSwagger.InstanceName("admin")))
	}

	adg := g.Group("/api/admin")
	r.LoginBind(adg)
	adg.POST("/user/register", r.adminUser().Register)

	r.ConfigBind(adg)

	adg.Use(middleware.BackendUserAuth(r.Services.UserService))
	adg.POST("/logout", r.adminLogin().Logout)
	r.UserBind(adg)
	r.GroupBind(adg)
	r.TagBind(adg)
	r.AddressBookBind(adg)
	r.PeerBind(adg)
	r.OauthBind(adg)
	r.LoginLogBind(adg)
	r.AuditBind(adg)
	r.AddressBookCollectionBind(adg)
	r.AddressBookCollectionRuleBind(adg)
	r.UserTokenBind(adg)

	r.ShareRecordBind(adg)
	r.MyBind(adg)

	r.RustdeskCmdBind(adg)
	r.DeviceGroupBind(adg)
	//访问静态文件
	//g.StaticFS("/upload", http.Dir(r.Config.Gin.ResourcesPath+"/upload"))
}

func (r Routes) RustdeskCmdBind(adg *gin.RouterGroup) {
	cont := &admin.Rustdesk{
		ServerCmdService: r.Services.ServerCmdService,
		Validator:        r.Validator,
		Config:           &r.Config,
	}
	rg := adg.Group("/rustdesk").Use(middleware.AdminPrivilege(r.Services.UserService))
	rg.POST("/sendCmd", cont.SendCmd)
	rg.GET("/cmdList", cont.CmdList)
	rg.POST("/cmdDelete", cont.CmdDelete)
	rg.POST("/cmdCreate", cont.CmdCreate)
}
func (r Routes) LoginBind(rg *gin.RouterGroup) {
	cont := r.adminLogin()
	rg.POST("/login", middleware.Limiter(r.LoginLimiter), cont.Login)
	rg.GET("/captcha", cont.Captcha)
	rg.GET("/login-options", cont.LoginOptions)
	rg.POST("/oidc/auth", cont.OidcAuth)
	rg.GET("/oidc/auth-query", cont.OidcAuthQuery)
}

func (r Routes) UserBind(rg *gin.RouterGroup) {
	aR := rg.Group("/user")
	{
		cont := r.adminUser()
		aR.GET("/current", cont.Current)
		aR.POST("/changeCurPwd", cont.ChangeCurPwd)
		aR.POST("/myOauth", cont.MyOauth)
		//aR.GET("/myPeer", cont.MyPeer)
		aR.POST("/groupUsers", cont.GroupUsers)
	}
	aRP := rg.Group("/user").Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := r.adminUser()
		aRP.GET("/list", cont.List)
		aRP.GET("/detail/:id", cont.Detail)
		aRP.POST("/create", cont.Create)
		aRP.POST("/update", cont.Update)
		aRP.POST("/delete", cont.Delete)
		aRP.POST("/changePwd", cont.UpdatePassword)
	}
}

func (r Routes) GroupBind(rg *gin.RouterGroup) {
	aR := rg.Group("/group").Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := &admin.Group{GroupService: r.Services.GroupService, Validator: r.Validator}
		aR.GET("/list", cont.List)
		aR.GET("/detail/:id", cont.Detail)
		aR.POST("/create", cont.Create)
		aR.POST("/update", cont.Update)
		aR.POST("/delete", cont.Delete)
	}
}

func (r Routes) DeviceGroupBind(rg *gin.RouterGroup) {
	aR := rg.Group("/device_group").Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := &admin.DeviceGroup{GroupService: r.Services.GroupService, Validator: r.Validator}
		aR.GET("/list", cont.List)
		aR.GET("/detail/:id", cont.Detail)
		aR.POST("/create", cont.Create)
		aR.POST("/update", cont.Update)
		aR.POST("/delete", cont.Delete)
	}
}

func (r Routes) TagBind(rg *gin.RouterGroup) {
	aR := rg.Group("/tag").Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := r.adminTag()
		aR.GET("/list", cont.List)
		aR.GET("/detail/:id", cont.Detail)
		aR.POST("/create", cont.Create)
		aR.POST("/update", cont.Update)
		aR.POST("/delete", cont.Delete)
	}
}

func (r Routes) AddressBookBind(rg *gin.RouterGroup) {
	aR := rg.Group("/address_book")
	{
		cont := r.adminAddressBook()
		aR.POST("/shareByWebClient", cont.ShareByWebClient)

		arp := aR.Use(middleware.AdminPrivilege(r.Services.UserService))
		arp.GET("/list", cont.List)
		//arp.GET("/detail/:id", cont.Detail)
		arp.POST("/create", cont.Create)
		arp.POST("/update", cont.Update)
		arp.POST("/delete", cont.Delete)
		arp.POST("/batchCreate", cont.BatchCreate)
		arp.POST("/batchCreateFromPeers", cont.BatchCreateFromPeers)

	}
}
func (r Routes) PeerBind(rg *gin.RouterGroup) {
	aR := rg.Group("/peer")
	aR.POST("/simpleData", r.adminPeer().SimpleData)
	aR.Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := r.adminPeer()
		aR.GET("/list", cont.List)
		aR.GET("/detail/:id", cont.Detail)
		aR.POST("/create", cont.Create)
		aR.POST("/update", cont.Update)
		aR.POST("/delete", cont.Delete)
		aR.POST("/batchDelete", cont.BatchDelete)
	}
}

func (r Routes) OauthBind(rg *gin.RouterGroup) {
	aR := rg.Group("/oauth")
	{
		cont := r.adminOauth()
		aR.POST("/confirm", cont.Confirm)
		aR.POST("/bind", cont.ToBind)
		aR.POST("/bindConfirm", cont.BindConfirm)
		aR.POST("/unbind", cont.Unbind)
		aR.GET("/info", cont.Info)
	}
	arp := aR.Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := r.adminOauth()
		arp.GET("/list", cont.List)
		arp.GET("/detail/:id", cont.Detail)
		arp.POST("/create", cont.Create)
		arp.POST("/update", cont.Update)
		arp.POST("/delete", cont.Delete)

	}

}
func (r Routes) LoginLogBind(rg *gin.RouterGroup) {
	cont := r.adminLoginLog()
	aR := rg.Group("/login_log").Use(middleware.AdminPrivilege(r.Services.UserService))
	aR.GET("/list", cont.List)
	aR.POST("/delete", cont.Delete)
	aR.POST("/batchDelete", cont.BatchDelete)
}
func (r Routes) AuditBind(rg *gin.RouterGroup) {
	cont := &admin.Audit{AuditService: r.Services.AuditService, Validator: r.Validator}
	aR := rg.Group("/audit_conn").Use(middleware.AdminPrivilege(r.Services.UserService))
	aR.GET("/list", cont.ConnList)
	aR.POST("/delete", cont.ConnDelete)
	aR.POST("/batchDelete", cont.BatchConnDelete)
	afR := rg.Group("/audit_file").Use(middleware.AdminPrivilege(r.Services.UserService))
	afR.GET("/list", cont.FileList)
	afR.POST("/delete", cont.FileDelete)
	afR.POST("/batchDelete", cont.BatchFileDelete)
}
func (r Routes) AddressBookCollectionBind(rg *gin.RouterGroup) {
	aR := rg.Group("/address_book_collection").Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := r.adminAddressBookCollection()
		aR.GET("/list", cont.List)
		aR.GET("/detail/:id", cont.Detail)
		aR.POST("/create", cont.Create)
		aR.POST("/update", cont.Update)
		aR.POST("/delete", cont.Delete)
	}

}
func (r Routes) AddressBookCollectionRuleBind(rg *gin.RouterGroup) {
	aR := rg.Group("/address_book_collection_rule").Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := r.adminAddressBookCollectionRule()
		aR.GET("/list", cont.List)
		aR.GET("/detail/:id", cont.Detail)
		aR.POST("/create", cont.Create)
		aR.POST("/update", cont.Update)
		aR.POST("/delete", cont.Delete)
	}
}
func (r Routes) UserTokenBind(rg *gin.RouterGroup) {
	aR := rg.Group("/user_token").Use(middleware.AdminPrivilege(r.Services.UserService))
	cont := &admin.UserToken{UserService: r.Services.UserService, Validator: r.Validator}
	aR.GET("/list", cont.List)
	aR.POST("/delete", cont.Delete)
	aR.POST("/batchDelete", cont.BatchDelete)
}
func (r Routes) ConfigBind(rg *gin.RouterGroup) {
	aR := rg.Group("/config")
	rs := &admin.Config{Config: &r.Config, UserService: r.Services.UserService}

	aR.GET("/admin", rs.AdminConfig)

	aR.Use(middleware.BackendUserAuth(r.Services.UserService))
	aR.GET("/server", rs.ServerConfig)
	aR.GET("/app", rs.AppConfig)

}

func (r Routes) MyBind(rg *gin.RouterGroup) {
	{
		cont := r.adminShareRecord()
		rg.GET("/my/share_record/list", cont.ListMine)
		rg.POST("/my/share_record/delete", cont.DeleteMine)
		rg.POST("/my/share_record/batchDelete", cont.BatchDeleteMine)
	}

	{
		cont := r.adminAddressBook()
		rg.GET("/my/address_book/list", cont.ListMine)
		rg.POST("/my/address_book/create", cont.CreateMine)
		rg.POST("/my/address_book/update", cont.UpdateMine)
		rg.POST("/my/address_book/delete", cont.DeleteMine)
		rg.POST("/my/address_book/batchCreateFromPeers", cont.ImportMine)
		rg.POST("/my/address_book/batchUpdateTags", cont.BatchUpdateTags)
	}

	{
		cont := r.adminTag()
		rg.GET("/my/tag/list", cont.ListMine)
		rg.POST("/my/tag/create", cont.CreateMine)
		rg.POST("/my/tag/update", cont.UpdateMine)
		rg.POST("/my/tag/delete", cont.DeleteMine)
	}

	{
		cont := r.adminAddressBookCollection()
		rg.GET("/my/address_book_collection/list", cont.ListMine)
		rg.POST("/my/address_book_collection/create", cont.CreateMine)
		rg.POST("/my/address_book_collection/update", cont.UpdateMine)
		rg.POST("/my/address_book_collection/delete", cont.DeleteMine)
	}

	{
		cont := r.adminAddressBookCollectionRule()
		rg.GET("/my/address_book_collection_rule/list", cont.ListMine)
		rg.POST("/my/address_book_collection_rule/create", cont.CreateMine)
		rg.POST("/my/address_book_collection_rule/update", cont.UpdateMine)
		rg.POST("/my/address_book_collection_rule/delete", cont.DeleteMine)
	}
	{
		cont := r.adminPeer()
		rg.GET("/my/peer/list", cont.ListMine)

	}

	{
		cont := r.adminLoginLog()
		rg.GET("/my/login_log/list", cont.ListMine)
		rg.POST("/my/login_log/delete", cont.DeleteMine)
		rg.POST("/my/login_log/batchDelete", cont.BatchDeleteMine)
	}
}

func (r Routes) ShareRecordBind(rg *gin.RouterGroup) {
	aR := rg.Group("/share_record").Use(middleware.AdminPrivilege(r.Services.UserService))
	{
		cont := r.adminShareRecord()
		aR.GET("/list", cont.List)
		aR.POST("/delete", cont.Delete)
		aR.POST("/batchDelete", cont.BatchDelete)
	}

}

func (r Routes) passwordLogin() controller.PasswordLogin {
	return controller.PasswordLogin{Users: r.Services.UserService, Logger: r.Logger, Limiter: r.LoginLimiter, Validate: r.Validator.ValidStruct}
}

func (r Routes) adminAddressBookCollectionRule() *admin.AddressBookCollectionRule {
	return &admin.AddressBookCollectionRule{
		AddressBookService: r.Services.AddressBookService,
		Validator:          r.Validator,
	}
}

func (r Routes) adminAddressBookCollection() *admin.AddressBookCollection {
	return &admin.AddressBookCollection{
		AddressBookService: r.Services.AddressBookService,
		Validator:          r.Validator,
	}
}

func (r Routes) adminAddressBook() *admin.AddressBook {
	return &admin.AddressBook{AddressBookService: r.Services.AddressBookService, Validator: r.Validator}
}

func (r Routes) adminLoginLog() *admin.LoginLog {
	return &admin.LoginLog{LoginLogService: r.Services.LoginLogService, Validator: r.Validator}
}

func (r Routes) adminLogin() *admin.Login {
	return &admin.Login{
		Config:       &r.Config,
		OauthService: r.Services.OauthService,
		Password:     r.passwordLogin(),
	}
}

func (r Routes) adminOauth() *admin.Oauth {
	return &admin.Oauth{
		OauthService: r.Services.OauthService,
		Config:       &r.Config,
		UserService:  r.Services.UserService,
		Validator:    r.Validator,
	}
}

func (r Routes) adminPeer() *admin.Peer {
	return &admin.Peer{PeerService: r.Services.PeerService, Validator: r.Validator}
}

func (r Routes) adminShareRecord() *admin.ShareRecord {
	return &admin.ShareRecord{ShareRecordService: r.Services.ShareRecordService, Validator: r.Validator}
}

func (r Routes) adminTag() *admin.Tag {
	return &admin.Tag{
		TagService:  r.Services.TagService,
		UserService: r.Services.UserService,
		Validator:   r.Validator,
	}
}

func (r Routes) adminUser() *admin.User {
	return &admin.User{
		UserService:  r.Services.UserService,
		Validator:    r.Validator,
		OauthService: r.Services.OauthService,
		GroupService: r.Services.GroupService,
		Config:       &r.Config,
	}
}
