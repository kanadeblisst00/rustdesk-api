package response

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/sirupsen/logrus"
)

type Response struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data"`
}
type PageData struct {
	Page  int         `json:"page"`
	Total int         `json:"total"`
	List  interface{} `json:"list"`
}

type DataResponse struct {
	Total uint        `json:"total"`
	Data  interface{} `json:"data"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}

func SendResponse(c *gin.Context, code int, message string, data interface{}) {
	c.JSON(http.StatusOK, Response{
		code, message, data,
	})
}

func Success(c *gin.Context, data interface{}) {
	SendResponse(c, 0, "success", data)
}

func Fail(c *gin.Context, code int, message string) {
	SendResponse(c, code, message, nil)
}

func Error(c *gin.Context, message string) {
	c.JSON(http.StatusBadRequest, ErrorResponse{
		Error: message,
	})
}

type ServerConfigResponse struct {
	IdServer    string `json:"id_server"`
	Key         string `json:"key"`
	RelayServer string `json:"relay_server"`
	ApiServer   string `json:"api_server"`
}

// Localize binds only the translation function to this request.
func Localize(factory app.Localizer, logger *logrus.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		lang := c.GetHeader("Accept-Language")
		var localizer *i18n.Localizer
		c.Set("translate", func(id string, data map[string]any) string {
			if localizer == nil {
				localizer = factory(lang)
			}
			msg, err := localizer.Localize(&i18n.LocalizeConfig{DefaultMessage: &i18n.Message{ID: id}, TemplateData: data})
			if err != nil {
				logger.Warn("LocalizeMessage Error: " + err.Error())
				return id
			}
			return msg
		})
		c.Next()
	}
}

func TranslateMsg(c *gin.Context, id string) string {
	return TranslateTempMsg(c, id, nil)
}

func TranslateTempMsg(c *gin.Context, id string, data map[string]any) string {
	translate := c.MustGet("translate").(func(string, map[string]any) string)
	return translate(id, data)
}

func TranslateParamMsg(c *gin.Context, id string, params ...string) string {
	data := make(map[string]any, len(params))
	for i, v := range params {
		data[fmt.Sprintf("P%d", i)] = v
	}
	return TranslateTempMsg(c, id, data)
}
