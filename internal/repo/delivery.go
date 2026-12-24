package repo

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/policy"
)

// FinishDelivery closes a claimed pair after the send middleware returns.
func (r *Repo) FinishDelivery(record *models.ForwardRecord, messageID int, seq int64, decision policy.Decision, now time.Time) error {
	switch decision {
	case policy.Alerted:
		return r.MarkAlertSent(record.ID, messageID, now)
	case policy.AlbumAlertSuppressed:
		return markSilent(r.db, record.ID, messageID, decision)
	case policy.CooldownSuppressed, policy.SendFailed:
		return r.db.Transaction(func(tx *gorm.DB) error {
			if err := markSilent(tx, record.ID, messageID, decision); err != nil {
				return err
			}
			return New(tx).RevertPairClaim(record, seq)
		})
	default:
		return fmt.Errorf("unexpected delivery decision %q", decision)
	}
}

func markSilent(tx *gorm.DB, recordID uint64, messageID int, reason policy.Decision) error {
	result := tx.Model(&models.ForwardLog{}).
		Where("record_id = ? AND target_msg_id = ? AND alerted_at IS NULL AND silent_reason IS NULL", recordID, messageID).
		UpdateColumn("silent_reason", reason)
	if result.Error != nil {
		return fmt.Errorf("save silent reason: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("missing or finalized occurrence for record %d, message %d", recordID, messageID)
	}
	return nil
}

// MarkAlertSent preserves the first confirmation time across retries.
func (r *Repo) MarkAlertSent(recordID uint64, messageID int, sentAt time.Time) error {
	result := r.db.Model(&models.ForwardLog{}).
		Where("record_id = ? AND target_msg_id = ? AND silent_reason IS NULL", recordID, messageID).
		UpdateColumn("alerted_at", gorm.Expr("COALESCE(alerted_at, ?)", sentAt.UTC()))
	if result.Error != nil {
		return fmt.Errorf("mark alert sent: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("mark alert sent: %w", gorm.ErrRecordNotFound)
	}
	return nil
}

// RevertPairClaim 在配对后的提醒没有真正发出（发送失败或被冷却抑制）时，
// 把该对的 pending 状态恢复为 true，使后续出现仍能重新触发提醒。
//
// 回滚是条件更新：只有本次出现的 forward_count 仍是最新值、且 pending 仍为 false
// 时才恢复。若期间已有后续出现推进了状态（例如它开启或完成了新的一对），
// 则不做任何修改，避免覆盖它的配对结果。
func (r *Repo) RevertPairClaim(rec *models.ForwardRecord, seq int64) error {
	result := r.db.Model(&models.ForwardRecord{}).
		Where("id = ? AND pending_pair = ? AND forward_count = ?", rec.ID, false, seq).
		Update("pending_pair", true)
	if result.Error != nil {
		return fmt.Errorf("revert pair claim: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		pending := true
		rec.PendingPair = &pending
	}
	return nil
}
