package app

import (
	"reflect"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/locales/en"
	"github.com/go-playground/locales/es"
	"github.com/go-playground/locales/fr"
	"github.com/go-playground/locales/ko"
	"github.com/go-playground/locales/ru"
	"github.com/go-playground/locales/zh_Hans_CN"
	"github.com/go-playground/locales/zh_Hant"
	ut "github.com/go-playground/universal-translator"
	"github.com/go-playground/validator/v10"
	en_translations "github.com/go-playground/validator/v10/translations/en"
	es_translations "github.com/go-playground/validator/v10/translations/es"
	fr_translations "github.com/go-playground/validator/v10/translations/fr"
	ko_translations "github.com/go-playground/validator/v10/translations/ko"
	ru_translations "github.com/go-playground/validator/v10/translations/ru"
	zh_translations "github.com/go-playground/validator/v10/translations/zh"
	zh_tw_translations "github.com/go-playground/validator/v10/translations/zh_tw"
)

func NewValidator(defaultLang string) *Validator {
	validate := validator.New()

	// 定义不同的语言翻译
	enT := en.New()
	cn := zh_Hans_CN.New()
	koT := ko.New()
	ruT := ru.New()
	esT := es.New()
	frT := fr.New()
	zhTwT := zh_Hant.New()

	uni := ut.New(enT, cn, koT, ruT, esT, frT, zhTwT)

	enTrans, _ := uni.GetTranslator("en")
	zhTrans, _ := uni.GetTranslator("zh_Hans_CN")
	koTrans, _ := uni.GetTranslator("ko")
	ruTrans, _ := uni.GetTranslator("ru")
	esTrans, _ := uni.GetTranslator("es")
	frTrans, _ := uni.GetTranslator("fr")
	zhTwTrans, _ := uni.GetTranslator("zh_Hant")

	err := zh_translations.RegisterDefaultTranslations(validate, zhTrans)
	if err != nil {
		panic(err)
	}
	err = en_translations.RegisterDefaultTranslations(validate, enTrans)
	if err != nil {
		panic(err)
	}

	err = ko_translations.RegisterDefaultTranslations(validate, koTrans)
	if err != nil {
		panic(err)
	}
	err = ru_translations.RegisterDefaultTranslations(validate, ruTrans)
	if err != nil {
		panic(err)
	}
	err = es_translations.RegisterDefaultTranslations(validate, esTrans)
	if err != nil {
		panic(err)
	}
	err = fr_translations.RegisterDefaultTranslations(validate, frTrans)
	if err != nil {
		panic(err)
	}
	err = zh_tw_translations.RegisterDefaultTranslations(validate, zhTwTrans)
	if err != nil {
		panic(err)
	}

	validate.RegisterTagNameFunc(func(field reflect.StructField) string {
		label := field.Tag.Get("label")
		if label == "" {
			return field.Name
		}
		return label
	})
	return &Validator{validate: validate, translations: uni, defaultLang: defaultLang}
}

type Validator struct {
	validate     *validator.Validate
	translations *ut.UniversalTranslator
	defaultLang  string
}

func (v *Validator) ValidStruct(c *gin.Context, value any) []string {
	return v.messages(c, v.validate.Struct(value))
}
func (v *Validator) ValidVar(c *gin.Context, value any, tag string) []string {
	return v.messages(c, v.validate.Var(value, tag))
}
func (v *Validator) messages(c *gin.Context, err error) []string {
	if err == nil {
		return nil
	}
	fields, ok := err.(validator.ValidationErrors)
	if !ok {
		return []string{err.Error()}
	}
	lang := c.GetHeader("Accept-Language")
	if lang == "" {
		lang = v.defaultLang
	}
	translator := v.translator(lang)
	messages := make([]string, 0, len(fields))
	for _, field := range fields {
		messages = append(messages, field.Translate(translator))
	}
	return messages
}

func (v *Validator) translator(lang string) ut.Translator {
	switch lang {
	case "zh_CN", "zh-CN", "zh":
		lang = "zh_Hans_CN"
	case "zh_TW", "zh-TW", "zh-tw":
		lang = "zh_Hant"
	case "ko", "ru", "es", "fr":
	default:
		lang = "en"
	}
	trans, _ := v.translations.GetTranslator(lang)
	return trans
}
