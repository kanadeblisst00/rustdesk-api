package service

import (
	"os"
	"sync"
)

type AppService struct {
	version   string
	startTime string
	once      sync.Once
}

func (a *AppService) GetAppVersion() string {
	a.once.Do(func() {
		v, err := os.ReadFile("resources/version")
		if err != nil {
			return
		}
		a.version = string(v)

	})
	return a.version
}

// GetStartTime
func (a *AppService) GetStartTime() string {
	return a.startTime
}
