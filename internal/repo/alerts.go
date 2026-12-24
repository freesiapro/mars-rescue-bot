package repo

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"mars-rescue-bot/internal/models"
)

// MarkAlertSent preserves the first confirmation time across retries.
func (r *Repo) MarkAlertSent(recordID uint64, messageID int, sentAt time.Time) error {
	result := r.db.Model(&models.ForwardLog{}).
		Where("record_id = ? AND target_msg_id = ?", recordID, messageID).
		UpdateColumn("alerted_at", gorm.Expr("COALESCE(alerted_at, ?)", sentAt.UTC()))
	if result.Error != nil {
		return fmt.Errorf("mark alert sent: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("mark alert sent: %w", gorm.ErrRecordNotFound)
	}
	return nil
}

func (r *Repo) sentAlerts(chatID int64, since time.Time) *gorm.DB {
	query := r.db.Table("forward_logs AS l").
		Joins("JOIN forward_records AS r ON r.id = l.record_id").
		Where("r.chat_id = ? AND l.alerted_at IS NOT NULL", chatID)
	if !since.IsZero() {
		query = query.Where("l.alerted_at >= ?", since.UTC())
	}
	return query
}

func (r *Repo) GetTopRescuers(chatID int64, since time.Time, limit int) ([]models.UserStats, error) {
	var stats []models.UserStats
	err := r.sentAlerts(chatID, since).
		Select("l.sender_id AS user_id, COUNT(*) AS rescue_count").
		Group("l.sender_id").Order("rescue_count DESC, l.sender_id ASC").
		Limit(limit).Scan(&stats).Error
	if err != nil {
		return nil, fmt.Errorf("get top rescuers: %w", err)
	}
	return stats, nil
}

func (r *Repo) CountUserAlerts(chatID, userID int64, since time.Time) (int64, error) {
	var count int64
	err := r.sentAlerts(chatID, since).Where("l.sender_id = ?", userID).Count(&count).Error
	if err != nil {
		return 0, fmt.Errorf("count user alerts: %w", err)
	}
	return count, nil
}

func (r *Repo) LastUserAlert(chatID, userID int64) (time.Time, bool, error) {
	var row models.ForwardLog
	err := r.sentAlerts(chatID, time.Time{}).
		Select("l.alerted_at").Where("l.sender_id = ?", userID).
		Order("l.alerted_at DESC").Limit(1).Scan(&row).Error
	if err != nil {
		return time.Time{}, false, fmt.Errorf("last user alert: %w", err)
	}
	if row.AlertedAt == nil {
		return time.Time{}, false, nil
	}
	return *row.AlertedAt, true, nil
}
