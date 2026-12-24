package models

import (
	"time"

	"mars-rescue-bot/internal/policy"
)

// ForwardRecord 记录群聊中被重复发送的内容。
type ForwardRecord struct {
	ID               uint64 `gorm:"primaryKey"`
	ChatID           int64  `gorm:"notNull;index:idx_chat_key,unique;index:idx_chat_forward_count,priority:1"`
	ContentKey       string `gorm:"notNull;index:idx_chat_key,unique"` // "channel:123:456" / "text:abc..."
	ForwardCount     int    `gorm:"default:1;index:idx_chat_forward_count,priority:2"`
	FirstTargetMsgID int
	// FirstSenderID 是内容首次出现时的发送者。0 表示历史记录或未知。
	FirstSenderID int64 `gorm:"default:0"`
	// PendingPair 表示当前是否存在一个尚未配对的出现：
	//   1/true  = 有一次出现正在等待下一次相同内容来组成一对；
	//   false = the previous pair was consumed, including album suppression.
	// 使用指针是为了兼容升级前已有的行：AutoMigrate 新增列时旧行为 NULL，
	// 读取时按 ForwardCount 的奇偶推导（旧数据每次出现都会自增计数，
	// 因此计数为奇数说明还有一个未配对的出现）。新写入的行总是显式赋值。
	PendingPair *bool
	// LastOccurrenceMsgID 是最近一次出现的消息 ID，用于识别同一波连续刷屏。
	// 使用指针是为了兼容旧行：AutoMigrate 新增列后旧行为 NULL，表示无法判断
	// 相邻关系，下一次出现按普通配对处理并把该列补上。
	LastOccurrenceMsgID *int
	CreatedAt           time.Time `gorm:"autoCreateTime"`
	UpdatedAt           time.Time `gorm:"autoUpdateTime;index"`
}

func (ForwardRecord) TableName() string {
	return "forward_records"
}

// ForwardLog tracks an occurrence. Only confirmed alerts contribute to stats.
type ForwardLog struct {
	ID          uint64 `gorm:"primaryKey"`
	RecordID    uint64 `gorm:"notNull;index:idx_record_sender,priority:1;uniqueIndex:idx_record_target_msg,priority:1"`
	SenderID    int64  `gorm:"notNull;index:idx_record_sender,priority:2"`
	TargetMsgID int    `gorm:"notNull;index;uniqueIndex:idx_record_target_msg,priority:2"`
	// MessageUnix 是这条消息出现在群里时的 Telegram date（Unix 秒）。
	// 只存数字时间，不存原文。为空表示升级前的旧流水，无法按“原作者 + 时间”辨认转发。
	MessageUnix  *int64    `gorm:"column:message_unix"`
	CreatedAt    time.Time `gorm:"autoCreateTime;index"`
	SilentReason *policy.Decision
	AlertedAt    *time.Time `gorm:"index:idx_sent_alerts,where:alerted_at IS NOT NULL"`
}

func (ForwardLog) TableName() string {
	return "forward_logs"
}

// UserStats 排行榜用户统计。
// Username/FirstName 仅为兼容旧数据库保留：新数据不再写入，升级时会清空历史值。
// 榜单与展示均以 user_id 为准，姓名由进程内缓存 + getChatMember 实时解析。
type UserStats struct {
	UserID      int64     `gorm:"primaryKey"`
	Username    string    `gorm:"size:255"`
	FirstName   string    `gorm:"size:255"`
	RescueCount int       `gorm:"default:0"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime"`
}

func (UserStats) TableName() string {
	return "user_stats"
}

// ChatSettings 保存群级治理配置。
// 只包含开关与数值配置，不保存任何消息内容。
type ChatSettings struct {
	ChatID          int64 `gorm:"primaryKey"`
	Enabled         bool
	CooldownSeconds int
	MentionEnabled  bool
	UpdatedBy       int64
	CreatedAt       time.Time `gorm:"autoCreateTime"`
	UpdatedAt       time.Time `gorm:"autoUpdateTime"`
}

func (ChatSettings) TableName() string {
	return "chat_settings"
}

// ChatIgnoredUser 保存群级忽略名单。
// 只保存群 ID 与用户 ID，不保存消息内容或用户名快照。
type ChatIgnoredUser struct {
	ID        uint64 `gorm:"primaryKey"`
	ChatID    int64  `gorm:"notNull;uniqueIndex:idx_chat_ignored_user,priority:1"`
	UserID    int64  `gorm:"notNull;uniqueIndex:idx_chat_ignored_user,priority:2"`
	CreatedBy int64
	CreatedAt time.Time `gorm:"autoCreateTime"`
}

func (ChatIgnoredUser) TableName() string {
	return "chat_ignored_users"
}
