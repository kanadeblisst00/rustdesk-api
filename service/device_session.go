package service

import (
	"database/sql"
	"sort"
	"time"

	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
)

type deviceIdentity struct {
	id, uuid string
}

func (d deviceIdentity) complete() bool {
	return d.id != "" && d.uuid != ""
}

func (d deviceIdentity) lockPeer(tx *gorm.DB) (*model.Peer, error) {
	if !d.complete() {
		return nil, nil
	}
	// Acquire the write lock before reading sessions. SQLite has no row-level
	// FOR UPDATE, so use a no-op update which also works with that driver.
	if err := tx.Model(&model.Peer{}).Where("id = ? AND uuid = ?", d.id, d.uuid).
		UpdateColumn("user_id", gorm.Expr("user_id")).Error; err != nil {
		return nil, err
	}
	return d.findPeer(tx)
}

func (d deviceIdentity) findPeer(tx *gorm.DB) (*model.Peer, error) {
	var peers []model.Peer
	if err := tx.Where("id = ? AND uuid = ?", d.id, d.uuid).Limit(2).Find(&peers).Error; err != nil {
		return nil, err
	}
	if len(peers) != 1 || peers[0].Id != d.id || peers[0].Uuid != d.uuid {
		return nil, nil
	}
	return &peers[0], nil
}

func (store *sessionStore) reconcileDeviceOwner(tx *gorm.DB, peer *model.Peer) error {
	if peer == nil || (peer.UserId != 0 && !peer.SessionBound) {
		return nil
	}
	now := time.Now().Unix()
	var sessions []model.UserToken
	if err := tx.Model(&model.UserToken{}).
		Select("user_tokens.user_id", "user_tokens.device_id", "user_tokens.device_uuid",
			"user_tokens.token_digest", "user_tokens.expired_at", "user_tokens.jwt_expires_at", "user_tokens.jwt_proof").
		Joins("JOIN users ON users.id = user_tokens.user_id").
		Where("device_id = ? AND device_uuid = ? AND expired_at >= ? AND users.status = ?",
			peer.Id, peer.Uuid, now, model.COMMON_STATUS_ENABLE).
		Order("user_tokens.id").Find(&sessions).Error; err != nil {
		return err
	}
	var ownerID uint
	for _, session := range sessions {
		if session.DeviceId != peer.Id || session.DeviceUuid != peer.Uuid {
			continue
		}
		if !store.activeSession(&session, now) {
			continue
		}
		if session.UserId == peer.UserId {
			return nil
		}
		if ownerID == 0 {
			ownerID = session.UserId
		}
	}
	if peer.UserId == ownerID && peer.SessionBound == (ownerID != 0) {
		return nil
	}
	return tx.Model(peer).UpdateColumns(map[string]any{
		"user_id": ownerID, "session_bound": ownerID != 0,
	}).Error
}

func (store *sessionStore) revokeDeviceSessions(scope func(*gorm.DB) *gorm.DB) error {
	var tokens []model.UserToken
	if err := scope(store.db.Model(&model.UserToken{})).
		Select("id", "device_id", "device_uuid").Find(&tokens).Error; err != nil {
		return err
	}
	// Later device locks may be acquired after other sessions commit.
	return store.db.Transaction(func(tx *gorm.DB) error {
		return store.revokeSelectedSessions(tx, tokens)
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

func (store *sessionStore) revokeSelectedSessions(tx *gorm.DB, tokens []model.UserToken) error {
	if len(tokens) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(tokens))
	devices := make(map[deviceIdentity]bool)
	var identities []deviceIdentity
	for _, token := range tokens {
		ids = append(ids, token.Id)
		device := deviceIdentity{token.DeviceId, token.DeviceUuid}
		if device.complete() && !devices[device] {
			devices[device] = true
			identities = append(identities, device)
		}
	}
	sort.Slice(identities, func(i, j int) bool {
		if identities[i].id == identities[j].id {
			return identities[i].uuid < identities[j].uuid
		}
		return identities[i].id < identities[j].id
	})

	peers := make([]*model.Peer, 0, len(identities))
	for _, device := range identities {
		peer, err := device.lockPeer(tx)
		if err != nil {
			return err
		}
		peers = append(peers, peer)
	}
	if err := deleteSessionIDs(tx, ids); err != nil {
		return err
	}
	for _, peer := range peers {
		if err := store.reconcileDeviceOwner(tx, peer); err != nil {
			return err
		}
	}
	return nil
}

func deleteSessionIDs(tx *gorm.DB, ids []uint) error {
	const batchSize = 500
	for len(ids) > 0 {
		n := min(batchSize, len(ids))
		if err := tx.Where("id IN ?", ids[:n]).Delete(&model.UserToken{}).Error; err != nil {
			return err
		}
		ids = ids[n:]
	}
	return nil
}
