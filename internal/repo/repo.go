package repo

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/policy"
)

type Repo struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Repo {
	return &Repo{db: db}
}

// messageUnixPtr 把 Telegram date 收成可空列。0 和负数表示未知，写成 NULL，
// 这样升级前的调用和新消息缺少 date 时都不会被当成 1970 年。
func messageUnixPtr(unix int64) *int64 {
	if unix <= 0 {
		return nil
	}
	v := unix
	return &v
}

// FindOrCreateRecord 返回 (chat, key) 对应的记录。
//
// The initial occurrence and its log are created in one transaction.
func (r *Repo) FindOrCreateRecord(chatID int64, key string, targetMsgID int, senderID, messageUnix int64) (*models.ForwardRecord, bool, error) {
	pending := true
	lastMsgID := targetMsgID
	rec := models.ForwardRecord{
		ChatID:              chatID,
		ContentKey:          key,
		FirstTargetMsgID:    targetMsgID,
		FirstSenderID:       senderID,
		PendingPair:         &pending,
		LastOccurrenceMsgID: &lastMsgID,
	}
	isNew := false

	err := r.db.Transaction(func(tx *gorm.DB) error {
		// INSERT ... ON CONFLICT DO NOTHING 依赖 (chat_id, content_key) 唯一索引，
		// 把“查不到再创建”合并为单条原子语句，避免并发下重复插入。
		result := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "chat_id"}, {Name: "content_key"}},
			DoNothing: true,
		}).Create(&rec)
		if result.Error != nil {
			return fmt.Errorf("create record: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			if err := tx.Where("chat_id = ? AND content_key = ?", chatID, key).First(&rec).Error; err != nil {
				return fmt.Errorf("find record: %w", err)
			}
			return nil
		}
		isNew = true

		log := models.ForwardLog{RecordID: rec.ID, SenderID: senderID, TargetMsgID: targetMsgID, MessageUnix: messageUnixPtr(messageUnix)}
		if err := tx.Create(&log).Error; err != nil {
			return fmt.Errorf("create first log: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}

	return &rec, isNew, nil
}

func (r *Repo) IncrementAndLog(rec *models.ForwardRecord, targetMsgID int, senderID int64) error {
	_, err := r.DecideAndLog(rec, targetMsgID, senderID, policy.AdjacentGap, policy.AdjacentWindow, 0, time.Now())
	return err
}

func (r *Repo) HasSenderForwarded(recordID uint64, senderID int64) (bool, error) {
	var count int64
	err := r.db.Model(&models.ForwardLog{}).
		Where("record_id = ? AND sender_id = ?", recordID, senderID).
		Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("check sender: %w", err)
	}
	return count > 0, nil
}

// UpsertUserStats 确保 user_stats 中存在该用户的 ID 行。
// 不写入 username/first_name：姓名只在进程内缓存，展示时实时解析。
func (r *Repo) UpsertUserStats(userID int64) error {
	stats := models.UserStats{UserID: userID}
	if err := r.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoNothing: true,
	}).Create(&stats).Error; err != nil {
		return fmt.Errorf("upsert user stats: %w", err)
	}
	return nil
}
