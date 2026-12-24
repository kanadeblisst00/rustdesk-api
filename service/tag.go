package service

import (
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

type TagService struct {
	db *gorm.DB
}

func (s *TagService) InfoByUserIdAndNameAndCollectionId(userid uint, name string, cid uint) *model.Tag {
	p := &model.Tag{}
	s.db.Where("user_id = ? and name = ? and collection_id = ?", userid, name, cid).First(p)
	return p
}

// InfoById 根据用户id取用户信息
func (s *TagService) InfoById(id uint) *model.Tag {
	u := &model.Tag{}
	s.db.Where("id = ?", id).First(u)
	return u
}

// Create 创建
func (s *TagService) Create(u *model.Tag) error {
	res := s.db.Create(u).Error
	return res
}
func (s *TagService) Delete(u *model.Tag) error {
	return s.db.Delete(u).Error
}

// Update 更新
func (s *TagService) Update(u *model.Tag) error {
	return s.db.Model(u).Select("*").Omit("created_at").Updates(u).Error
}
