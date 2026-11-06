package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lejianwen/rustdesk-api/v2/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AuditService struct {
}

func (as *AuditService) AuditConnList(page, pageSize uint, where func(tx *gorm.DB)) (res *model.AuditConnList) {
	res = &model.AuditConnList{}
	page, pageSize = NormalizePagination(page, pageSize)
	res.Page = int64(page)
	res.PageSize = int64(pageSize)
	tx := DB.Model(&model.AuditConn{})
	if where != nil {
		where(tx)
	}
	tx.Count(&res.Total)
	tx.Scopes(Paginate(page, pageSize))
	tx.Find(&res.AuditConns)
	return
}

func (as *AuditService) RecordAuditConn(report *model.AuditConn, nonce string, payload []byte) error {
	return recordAudit(auditReceiptKey{kind: "conn", peerID: report.PeerId, uuid: report.Uuid, nonce: nonce}, payload, func(tx *gorm.DB) error {
		if report.Action == model.AuditActionNew {
			return tx.Create(report).Error
		}
		changes := &model.AuditConn{FromPeer: report.FromPeer, FromName: report.FromName, SessionId: report.SessionId, Type: report.Type}
		if report.Action == model.AuditActionClose {
			changes = &model.AuditConn{CloseTime: time.Now().Unix()}
		}
		var current model.AuditConn
		err := tx.Where("peer_id = ? AND conn_id = ? AND uuid = ? AND close_time = 0",
			report.PeerId, report.ConnId, report.Uuid).Order("id DESC").First(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.Model(&current).Where("close_time = 0").Updates(changes).Error
	})
}

func (as *AuditService) DeleteAuditConn(u *model.AuditConn) error {
	return DB.Delete(u).Error
}

// ConnInfoById
func (as *AuditService) ConnInfoById(id uint) (res *model.AuditConn) {
	res = &model.AuditConn{}
	DB.Where("id = ?", id).First(res)
	return
}

// FileInfoById
func (as *AuditService) FileInfoById(id uint) (res *model.AuditFile) {
	res = &model.AuditFile{}
	DB.Where("id = ?", id).First(res)
	return
}

func (as *AuditService) AuditFileList(page, pageSize uint, where func(tx *gorm.DB)) (res *model.AuditFileList) {
	res = &model.AuditFileList{}
	page, pageSize = NormalizePagination(page, pageSize)
	res.Page = int64(page)
	res.PageSize = int64(pageSize)
	tx := DB.Model(&model.AuditFile{})
	if where != nil {
		where(tx)
	}
	tx.Count(&res.Total)
	tx.Scopes(Paginate(page, pageSize))
	tx.Find(&res.AuditFiles)
	return
}

func (as *AuditService) RecordAuditFile(report *model.AuditFile, nonce string, payload []byte) error {
	return recordAudit(auditReceiptKey{kind: "file", peerID: report.PeerId, uuid: report.Uuid, nonce: nonce}, payload, func(tx *gorm.DB) error {
		return tx.Create(report).Error
	})
}

func (as *AuditService) DeleteAuditFile(u *model.AuditFile) error {
	return DB.Delete(u).Error
}

// Update 更新
func (as *AuditService) UpdateAuditFile(u *model.AuditFile) error {
	return DB.Model(u).Updates(u).Error
}

func (as *AuditService) BatchDeleteAuditConn(ids []uint) error {
	return DB.Where("id in (?)", ids).Delete(&model.AuditConn{}).Error
}

func (as *AuditService) BatchDeleteAuditFile(ids []uint) error {
	return DB.Where("id in (?)", ids).Delete(&model.AuditFile{}).Error
}

var ErrAuditNonceConflict = errors.New("audit nonce already used for a different report")

type auditReceiptKey struct {
	kind   string
	peerID string
	uuid   string
	nonce  string
}

func recordAudit(key auditReceiptKey, payload []byte, write func(*gorm.DB) error) error {
	if key.nonce == "" {
		return write(DB)
	}

	keyHash := sha256.Sum256([]byte(fmt.Sprintf("%q %q %q %q", key.kind, key.peerID, key.uuid, key.nonce)))
	payloadHash := sha256.Sum256(payload)
	claimID, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	claim := model.AuditReceipt{
		Digest: hex.EncodeToString(keyHash[:]), ClaimID: claimID.String(),
		PayloadHash: hex.EncodeToString(payloadHash[:]),
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim).Error; err != nil {
			return err
		}
		// Read the claim rather than depending on dialect-specific affected-row counts.
		var stored model.AuditReceipt
		if err := tx.Take(&stored, "digest = ?", claim.Digest).Error; err != nil {
			return err
		}
		if stored.ClaimID == claim.ClaimID {
			return write(tx)
		}
		if stored.PayloadHash != claim.PayloadHash {
			return ErrAuditNonceConflict
		}
		return nil
	})
}

func (as *AuditService) PruneAuditReceipts(ctx context.Context, cutoff time.Time) error {
	return DB.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&model.AuditReceipt{}).Error
}
