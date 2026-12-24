package controller

import (
	"os"
	"path/filepath"

	"github.com/lejianwen/rustdesk-api/v2/config"
)

const (
	WebClientPath   = "/webclient"
	WebClientV2Path = "/webclient2"
)

// InstalledWebClient reports the preferred entry point, including the trailing slash used by the UI.
func InstalledWebClient(cfg *config.Config) string {
	if cfg.App.WebClient != 1 {
		return ""
	}
	if index, err := os.Stat(filepath.Join(cfg.Gin.ResourcesPath, "web2", "index.html")); err == nil && index.Mode().IsRegular() {
		return WebClientV2Path + "/"
	}
	return WebClientPath + "/"
}
