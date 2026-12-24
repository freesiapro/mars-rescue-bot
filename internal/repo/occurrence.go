package repo

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/policy"
)

type PairDecision struct {
	Decision policy.Decision
	Seq      int64
}

// DecideAndLog commits an occurrence and its pair transition together.
func (r *Repo) DecideAndLog(rec *models.ForwardRecord, targetMsgID int, senderID int64, adjacentGap int, adjacentWindow time.Duration, messageUnix int64, now time.Time) (*PairDecision, error) {
	if now.IsZero() {
		now = time.Now()
	}
	rule := policy.Adjacency{Gap: adjacentGap, Window: adjacentWindow}
	log := models.ForwardLog{RecordID: rec.ID, SenderID: senderID, TargetMsgID: targetMsgID, MessageUnix: messageUnixPtr(messageUnix)}
	var result PairDecision
	var pending bool
	lastID := targetMsgID
	err := r.db.Transaction(func(tx *gorm.DB) error {
		var current models.ForwardRecord
		if err := tx.Select("id", "forward_count", "pending_pair", "last_occurrence_msg_id", "updated_at").
			First(&current, rec.ID).Error; err != nil {
			return fmt.Errorf("read record: %w", err)
		}
		var existing int64
		if err := tx.Model(&models.ForwardLog{}).Where("record_id = ? AND target_msg_id = ?", rec.ID, targetMsgID).
			Count(&existing).Error; err != nil {
			return fmt.Errorf("check duplicate delivery: %w", err)
		}
		if existing > 0 {
			result = PairDecision{Decision: policy.DuplicateDelivery, Seq: int64(current.ForwardCount)}
			return nil
		}
		adjacent, err := isAdjacent(tx, rule, current, log, now)
		if err != nil {
			return err
		}
		step := policy.NextPair(current.PendingPair, current.ForwardCount, adjacent)
		pending = step.Pending
		if current.LastOccurrenceMsgID != nil {
			lastID = max(lastID, *current.LastOccurrenceMsgID)
		}
		result = PairDecision{Decision: step.Decision, Seq: int64(current.ForwardCount) + 1}
		update := tx.Model(&models.ForwardRecord{}).
			Where("id = ? AND forward_count = ? AND pending_pair IS ?", rec.ID, current.ForwardCount, current.PendingPair).
			Updates(map[string]interface{}{
				"pending_pair":           pending,
				"forward_count":          result.Seq,
				"last_occurrence_msg_id": lastID,
			})
		if update.Error != nil {
			return fmt.Errorf("update pair: %w", update.Error)
		}
		if update.RowsAffected != 1 {
			return fmt.Errorf("pair state changed for record %d", rec.ID)
		}
		if step.Decision != policy.ReadyToSend {
			log.SilentReason = &step.Decision
		}
		if err := tx.Create(&log).Error; err != nil {
			return fmt.Errorf("create log: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result.Decision != policy.DuplicateDelivery {
		rec.ForwardCount = int(result.Seq)
		rec.LastOccurrenceMsgID = &lastID
		rec.PendingPair = &pending
	}
	return &result, nil
}

func isAdjacent(tx *gorm.DB, rule policy.Adjacency, current models.ForwardRecord, log models.ForwardLog, now time.Time) (bool, error) {
	if current.LastOccurrenceMsgID == nil || !rule.Near(*current.LastOccurrenceMsgID, log.TargetMsgID) {
		return false, nil
	}
	var prev models.ForwardLog
	if err := tx.Select("message_unix", "created_at").Where("record_id = ?", current.ID).
		Order("id DESC").Limit(1).Find(&prev).Error; err != nil {
		return false, fmt.Errorf("read previous log: %w", err)
	}
	if prev.CreatedAt.IsZero() {
		prev.CreatedAt = current.UpdatedAt
	}
	return rule.Within(prev.MessageUnix, log.MessageUnix, prev.CreatedAt, now), nil
}
