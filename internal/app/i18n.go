package app

import (
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

func NewLocalizer(resources, defaultLang string) Localizer {
	bundle := i18n.NewBundle(language.English)
	bundle.RegisterUnmarshalFunc("toml", toml.Unmarshal)

	dir := resources + "/i18n"
	fileInfos, err := os.ReadDir(dir)
	if err != nil {
		panic(err)
	}
	for _, fileInfo := range fileInfos {
		//如果文件名不是.toml结尾
		if fileInfo.IsDir() || filepath.Ext(fileInfo.Name()) != ".toml" {
			continue
		}
		bundle.LoadMessageFile(filepath.Join(dir, fileInfo.Name()))
	}
	return func(lang string) *i18n.Localizer {
		if lang == "" {
			lang = defaultLang
		}
		if lang == "en" {
			return i18n.NewLocalizer(bundle, "en")
		}
		return i18n.NewLocalizer(bundle, lang, "en")
	}
}
