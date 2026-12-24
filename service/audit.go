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
	db *gorm.DB
}

type AuditFilter struct{ PeerID, FromPeer string }

func (f AuditFilter) apply(q *gorm.DB) *gorm.DB {
	if f.PeerID != "" {
		q = q.Where("peer_id LIKE ?", "%"+f.PeerID+"%")
	}
	if f.FromPeer != "" {
		q = q.Where("from_peer LIKE ?", "%"+f.FromPeer+"%")
	}
	return q.Order("id DESC")
}
func (as *AuditService) AuditConnList(ctx context.Context, page, size uint, filter AuditFilter) (*model.AuditConnList, error) {
	res := &model.AuditConnList{}
	q := as.db.WithContext(ctx).Model(&model.AuditConn{})
	q = filter.apply(q)
	var err error
	res.Pagination, err = readPage(q, page, size, &res.AuditConns)

	return res, err
}

func (as *AuditService) RecordAuditConn(report *model.AuditConn, nonce string, payload []byte) error {
	return as.recordAudit(auditReceiptKey{kind: "conn", peerID: report.PeerId, uuid: report.Uuid, nonce: nonce}, payload, func(tx *gorm.DB) error {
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
	return as.db.Delete(u).Error
}

// ConnInfoById
func (as *AuditService) ConnInfoById(id uint) (res *model.AuditConn) {
	res = &model.AuditConn{}
	as.db.Where("id = ?", id).First(res)
	return
}

// FileInfoById
func (as *AuditService) FileInfoById(id uint) (res *model.AuditFile) {
	res = &model.AuditFile{}
	as.db.Where("id = ?", id).First(res)
	return
}

func (as *AuditService) AuditFileList(ctx context.Context, page, size uint, filter AuditFilter) (*model.AuditFileList, error) {
	res := &model.AuditFileList{}
	q := as.db.WithContext(ctx).Model(&model.AuditFile{})
	q = filter.apply(q)
	var err error
	res.Pagination, err = readPage(q, page, size, &res.AuditFiles)

	return res, err
}

func (as *AuditService) RecordAuditFile(report *model.AuditFile, nonce string, payload []byte) error {
	return as.recordAudit(auditReceiptKey{kind: "file", peerID: report.PeerId, uuid: report.Uuid, nonce: nonce}, payload, func(tx *gorm.DB) error {
		return tx.Create(report).Error
	})
}

func (as *AuditService) DeleteAuditFile(u *model.AuditFile) error {
	return as.db.Delete(u).Error
}

func (as *AuditService) BatchDeleteAuditConn(ids []uint) error {
	return as.db.Where("id in (?)", ids).Delete(&model.AuditConn{}).Error
}

func (as *AuditService) BatchDeleteAuditFile(ids []uint) error {
	return as.db.Where("id in (?)", ids).Delete(&model.AuditFile{}).Error
}

var ErrAuditNonceConflict = errors.New("audit nonce already used for a different report")

type auditReceiptKey struct {
	kind   string
	peerID string
	uuid   string
	nonce  string
}

func (as *AuditService) recordAudit(key auditReceiptKey, payload []byte, write func(*gorm.DB) error) error {
	if key.nonce == "" {
		return write(as.db)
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
	return as.db.Transaction(func(tx *gorm.DB) error {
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
	return as.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&model.AuditReceipt{}).Error
}
