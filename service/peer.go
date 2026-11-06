package service

import (
	"errors"
	"strings"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PeerService struct {
}

var ErrPeerIdentityMismatch = errors.New("device ID and UUID do not match")

func (ps *PeerService) ReportDevice(report *model.Peer) error {
	if report == nil || strings.TrimSpace(report.Id) == "" || strings.TrimSpace(report.Uuid) == "" {
		return errors.New("device ID and UUID are required")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		// Write first: the unique ID index arbitrates concurrent first reports.
		// Avoid a read-to-write lock upgrade on SQLite and a failed transaction
		// from catching a uniqueness error on PostgreSQL.
		candidate := *report
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "id"}}, DoNothing: true,
		}).Create(&candidate).Error; err != nil {
			return err
		}
		var current model.Peer
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", report.Id).First(&current).Error; err != nil {
			return err
		}
		if err := updateReportedPeer(tx, &current, report); err != nil {
			return err
		}
		peer, err := (deviceIdentity{report.Id, report.Uuid}).findPeer(tx)
		if err != nil {
			return err
		}
		return reconcileDeviceOwner(tx, peer)
	})
}

// updateReportedPeer updates metadata for the registered UUID. A legacy
// record with no UUID can be initialized by its first valid report.
func updateReportedPeer(tx *gorm.DB, current, reported *model.Peer) error {
	if current.Id != reported.Id || (current.Uuid != "" && current.Uuid != reported.Uuid) {
		return ErrPeerIdentityMismatch
	}
	fields := map[string]any{"uuid": reported.Uuid}
	for field, value := range map[string]string{
		"cpu": reported.Cpu, "hostname": reported.Hostname, "memory": reported.Memory,
		"os": reported.Os, "username": reported.Username, "version": reported.Version,
	} {
		if value != "" {
			fields[field] = value
		}
	}

	update := tx.Model(&model.Peer{}).
		Where("row_id = ? AND id = ? AND (uuid = '' OR uuid = ?)", current.RowId, reported.Id, reported.Uuid).
		Updates(fields)
	if update.Error != nil {
		return update.Error
	}
	if update.RowsAffected == 0 {
		// Some drivers report no affected rows when all values already match.
		var stored model.Peer
		if err := tx.Select("id", "uuid").First(&stored, "row_id = ?", current.RowId).Error; err != nil {
			return err
		}
		if stored.Id != reported.Id || stored.Uuid != reported.Uuid {
			return ErrPeerIdentityMismatch
		}
	}
	return nil
}

func (ps *PeerService) TouchReportedPeer(peer *model.Peer, ip string, now int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		update := tx.Model(&model.Peer{}).
			Where("row_id = ? AND id = ? AND uuid = ? AND last_online_time <= ?", peer.RowId, peer.Id, peer.Uuid, now-30).
			Updates(map[string]any{"last_online_time": now, "last_online_ip": ip})
		if update.Error != nil || update.RowsAffected == 0 {
			return update.Error
		}
		current, err := (deviceIdentity{peer.Id, peer.Uuid}).findPeer(tx)
		if err != nil {
			return err
		}
		return reconcileDeviceOwner(tx, current)
	})
}

// FindById 根据id查找
func (ps *PeerService) FindById(id string) *model.Peer {
	p := &model.Peer{}
	DB.Where("id = ?", id).First(p)
	return p
}
func (ps *PeerService) InfoByRowId(id uint) *model.Peer {
	p := &model.Peer{}
	DB.Where("row_id = ?", id).First(p)
	return p
}

// ListByUserIds 根据用户id取列表
func (ps *PeerService) ListByUserIds(userIds []uint, page, pageSize uint) (res *model.PeerList) {
	res = &model.PeerList{}
	page, pageSize = NormalizePagination(page, pageSize)
	res.Page = int64(page)
	res.PageSize = int64(pageSize)
	tx := DB.Model(&model.Peer{})
	tx.Where("user_id in (?)", userIds)
	tx.Count(&res.Total)
	tx.Scopes(Paginate(page, pageSize))
	tx.Find(&res.Peers)
	return
}

func (ps *PeerService) List(page, pageSize uint, where func(tx *gorm.DB)) (res *model.PeerList) {
	res = &model.PeerList{}
	page, pageSize = NormalizePagination(page, pageSize)
	res.Page = int64(page)
	res.PageSize = int64(pageSize)
	tx := DB.Model(&model.Peer{})
	if where != nil {
		where(tx)
	}
	tx.Count(&res.Total)
	tx.Scopes(Paginate(page, pageSize))
	tx.Find(&res.Peers)
	return
}

// ListFilterByUserId 根据用户id过滤Peer列表
func (ps *PeerService) ListFilterByUserId(page, pageSize uint, where func(tx *gorm.DB), userId uint) (res *model.PeerList) {
	userWhere := func(tx *gorm.DB) {
		tx.Where("user_id = ?", userId)
		// 如果还有额外的筛选条件，执行它
		if where != nil {
			where(tx)
		}
	}
	return ps.List(page, pageSize, userWhere)
}

// Create 创建
func (ps *PeerService) Create(u *model.Peer) error {
	res := DB.Create(u).Error
	return res
}

// Delete removes the device and its sessions.
func (ps *PeerService) Delete(u *model.Peer) error {
	return ps.BatchDelete([]uint{u.RowId})
}

func (ps *PeerService) BatchDelete(ids []uint) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var peers []model.Peer
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("row_id IN ?", ids).Order("id, uuid, row_id").Find(&peers).Error; err != nil {
			return err
		}
		if err := tx.Where("row_id IN ?", ids).Delete(&model.Peer{}).Error; err != nil {
			return err
		}
		for _, peer := range peers {
			device := deviceIdentity{peer.Id, peer.Uuid}
			if !device.complete() {
				continue
			}
			var sessions []model.UserToken
			if err := tx.Select("id", "device_id", "device_uuid").
				Where("device_id = ? AND device_uuid = ?", device.id, device.uuid).Find(&sessions).Error; err != nil {
				return err
			}
			var sessionIDs []uint
			for _, session := range sessions {
				if session.DeviceId == device.id && session.DeviceUuid == device.uuid {
					sessionIDs = append(sessionIDs, session.Id)
				}
			}
			if err := deleteSessionIDs(tx, sessionIDs); err != nil {
				return err
			}
		}
		return nil
	})
}

// Update saves administrator edits and clears session-derived ownership when
// the edited device identity changes.
func (ps *PeerService) Update(u *model.Peer) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var current model.Peer
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, "row_id = ?", u.RowId).Error; err != nil {
			return err
		}
		clearOwner := current.SessionBound && ((u.Id != "" && u.Id != current.Id) || (u.Uuid != "" && u.Uuid != current.Uuid))
		if err := tx.Model(&current).Updates(u).Error; err != nil {
			return err
		}
		if clearOwner {
			return tx.Model(&current).UpdateColumns(map[string]any{"user_id": 0, "session_bound": false}).Error
		}
		return nil
	})
}
