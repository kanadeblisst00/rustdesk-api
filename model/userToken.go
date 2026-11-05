package model

type UserToken struct {
	IdModel
	UserId     uint   `json:"user_id" gorm:"default:0;not null;index"`
	DeviceUuid string `json:"device_uuid" gorm:"default:'';omitempty;index:idx_user_tokens_device_expiry,priority:2"`
	DeviceId   string `json:"device_id" gorm:"default:'';omitempty;index:idx_user_tokens_device_expiry,priority:1"`
	Token      string `json:"-" gorm:"default:'';not null;index"`
	ExpiredAt  int64  `json:"expired_at" gorm:"default:0;not null;index:idx_user_tokens_device_expiry,priority:3"`
	TimeModel
}

type UserTokenList struct {
	UserTokens []UserTokenListItem `json:"list"`
	Pagination
}

type UserTokenListItem struct {
	UserToken
	// Masked session fingerprint for display.
	TokenPreview string `json:"token" gorm:"-"`
}
