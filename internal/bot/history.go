package bot

import (
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/policy"
	"mars-rescue-bot/internal/repo"
)

type MessageHistory struct {
	Record       *models.ForwardRecord
	Logs         []models.ForwardLog
	SkipDecision string
}

// LookupHistory reads the original occurrence before considering current content.
// It never consults today's chat settings, cooldown, or album tracker.
func LookupHistory(r *repo.Repo, chatID int64, target *telebot.Message, secret string, members GroupMembership) (MessageHistory, error) {
	if skip := sourceDecision(target); skip != "" {
		return MessageHistory{SkipDecision: string(skip)}, nil
	}
	if target.Chat.ID != chatID {
		return MessageHistory{}, nil
	}
	record, err := r.FindMessageRecord(chatID, target.ID)
	if err != nil {
		return MessageHistory{}, err
	}
	if record == nil {
		content, err := InspectContent(r, chatID, target, secret, members)
		if err != nil || content.Key == "" {
			return MessageHistory{SkipDecision: content.SkipDecision}, err
		}
		record, _, err = r.FindRecordByKey(chatID, content.Key)
		if err != nil || record == nil {
			return MessageHistory{}, err
		}
	}
	logs, err := r.ListRecordLogs(record.ID)
	return MessageHistory{Record: record, Logs: logs}, err
}

// IsAdjacentRepeat 报告当前出现是否与前一条流水构成连续刷屏豁免：
// 两条不同消息的 ID 之差绝对值须落在 [1, AdjacentRepeatGap] 内，且在存在时间信息时
// 时间差绝对值不超过 AdjacentRepeatWindow（以兼容并发乱序到达）。
func IsAdjacentRepeat(prevMsgID, currMsgID int, prevUnix, currUnix *int64, prevAt, currAt time.Time) bool {
	rule := policy.Adjacency{Gap: AdjacentRepeatGap, Window: AdjacentRepeatWindow}
	return rule.Near(prevMsgID, currMsgID) && rule.Within(prevUnix, currUnix, prevAt, currAt)
}

// RecordedDecision never replays stateful middleware. Only legacy rows need inference.
func RecordedDecision(logs []models.ForwardLog, index int) policy.Decision {
	current := logs[index]
	if current.AlertedAt != nil {
		return policy.Alerted
	}
	if current.SilentReason != nil {
		switch *current.SilentReason {
		case policy.AdjacentRepeatExempt, policy.PairedSilent, policy.CooldownSuppressed, policy.AlbumAlertSuppressed, policy.SendFailed:
			return *current.SilentReason
		default:
			return ""
		}
	}
	if index == 0 {
		return ""
	}
	prev := logs[index-1]
	maxID := prev.TargetMsgID
	for _, earlier := range logs[:index-1] {
		maxID = max(maxID, earlier.TargetMsgID)
	}
	if IsAdjacentRepeat(maxID, current.TargetMsgID, prev.MessageUnix, current.MessageUnix, prev.CreatedAt, current.CreatedAt) {
		return policy.AdjacentRepeatExempt
	}
	return ""
}
