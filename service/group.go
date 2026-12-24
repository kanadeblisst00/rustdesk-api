package service

import (
	"context"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

type GroupService struct {
	db *gorm.DB
}

// InfoById 根据用户id取用户信息
func (us *GroupService) InfoById(id uint) *model.Group {
	u := &model.Group{}
	us.db.Where("id = ?", id).First(u)
	return u
}

func (us *GroupService) List(ctx context.Context, page, size uint, groupID *uint) (*model.GroupList, error) {
	res := &model.GroupList{}
	q := us.db.WithContext(ctx).Model(&model.Group{})
	if groupID != nil {
		q = q.Where("id = ?", *groupID)
	}
	var err error
	res.Pagination, err = readPage(q, page, size, &res.Groups)

	return res, err
}

// Create 创建
func (us *GroupService) Create(u *model.Group) error {
	res := us.db.Create(u).Error
	return res
}
func (us *GroupService) Delete(u *model.Group) error {
	return us.db.Delete(u).Error
}

// Update 更新
func (us *GroupService) Update(u *model.Group) error {
	return us.db.Model(u).Updates(u).Error
}

// DeviceGroupInfoById 根据用户id取用户信息
func (us *GroupService) DeviceGroupInfoById(id uint) *model.DeviceGroup {
	u := &model.DeviceGroup{}
	us.db.Where("id = ?", id).First(u)
	return u
}

func (us *GroupService) DeviceGroupList(ctx context.Context, page, size uint) (*model.DeviceGroupList, error) {
	res := &model.DeviceGroupList{}
	var err error
	res.Pagination, err = readPage(us.db.WithContext(ctx).Model(&model.DeviceGroup{}), page, size, &res.DeviceGroups)
	return res, err
}

func (us *GroupService) DeviceGroupCreate(u *model.DeviceGroup) error {
	res := us.db.Create(u).Error
	return res
}
func (us *GroupService) DeviceGroupDelete(u *model.DeviceGroup) error {
	return us.db.Delete(u).Error
}

func (us *GroupService) DeviceGroupUpdate(u *model.DeviceGroup) error {
	return us.db.Model(u).Updates(u).Error
}
