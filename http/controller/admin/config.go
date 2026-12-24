package admin

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/config"
	"github.com/lejianwen/rustdesk-api/v2/http/response"
	"github.com/lejianwen/rustdesk-api/v2/service"
)

type Config struct {
	Config      *config.Config
	UserService *service.UserService
}

// ServerConfig RUSTDESK服务配置
// @Tags ADMIN
// @Summary RUSTDESK服务配置
// @Description 服务配置,给webclient提供api-server
// @Accept  json
// @Produce  json
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /admin/config/server [get]
// @Security token
func (co *Config) ServerConfig(c *gin.Context) {
	cf := &response.ServerConfigResponse{
		IdServer:    co.Config.Rustdesk.IdServer,
		Key:         co.Config.Rustdesk.Key,
		RelayServer: co.Config.Rustdesk.RelayServer,
		ApiServer:   co.Config.Rustdesk.ApiServer,
	}
	response.Success(c, cf)
}

// AppConfig APP服务配置
// @Tags ADMIN
// @Summary APP服务配置
// @Description APP服务配置
// @Accept  json
// @Produce  json
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /admin/config/app [get]
// @Security token
func (co *Config) AppConfig(c *gin.Context) {
	webClientPath := ""
	if co.Config.App.WebClient == 1 {
		webClientPath = "/webclient/"
		if index, err := os.Stat(filepath.Join(co.Config.Gin.ResourcesPath, "web2", "index.html")); err == nil && index.Mode().IsRegular() {
			webClientPath = "/webclient2/"
		}
	}
	response.Success(c, &gin.H{
		"web_client":      co.Config.App.WebClient,
		"web_client_path": webClientPath,
	})
}

// AdminConfig ADMIN服务配置
// @Tags ADMIN
// @Summary ADMIN服务配置
// @Description ADMIN服务配置
// @Accept  json
// @Produce  json
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /admin/config/admin [get]
// @Security token
func (co *Config) AdminConfig(c *gin.Context) {

	auth, err := co.UserService.Authenticate(c.Request.Context(), c.GetHeader("api-token"))
	if err != nil {
		response.Success(c, &gin.H{
			"title": co.Config.Admin.Title,
		})
		return
	}

	hello := co.Config.Admin.Hello
	if hello == "" {
		helloFile := co.Config.Admin.HelloFile
		if helloFile != "" {
			b, err := os.ReadFile(helloFile)
			if err == nil && len(b) > 0 {
				hello = string(b)
			}
		}
	}

	//replace {{username}} to username
	hello = strings.Replace(hello, "{{username}}", auth.User.Username, -1)
	response.Success(c, &gin.H{
		"title": co.Config.Admin.Title,
		"hello": hello,
	})
}
