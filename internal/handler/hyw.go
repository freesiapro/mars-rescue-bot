package handler

import (
	"fmt"
	"strings"
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/bot"
	"mars-rescue-bot/internal/models"
)

const (
	hywUsage       = "请回复需要查询的消息并发送 /hyw，以只读方式查看该内容的记录状态、累计出现次数（含首次）及本次提醒情况。"
	hywPrivateHint = "此命令仅支持在群聊中使用。请在群聊中回复目标消息后发送 /hyw。"
	hywLookupError = "查询失败，请稍后重试。"
	hywNotRecorded = "📒 本群暂无该内容的记录。可能发送时未启用检测、发送者位于忽略名单中，或历史记录已超过保留期。"
	hywNotThisMsg  = "📒 本群存在相同内容的记录，但未包含此条消息。可能该消息发送时未被记录，或其单条流水已超过保留期，因此无法判断此条消息是否曾被检测或触发提醒。"
)

// handleHYW 是只读查询：根据被回复消息重新计算内容键，再查当前群的记录。
// 不调用 Processor，也不写 forward_records / forward_logs / user_stats。
func (h *CommandHandler) handleHYW(c telebot.Context) error {
	msg := c.Message()
	if msg == nil {
		return nil
	}
	// 已注册命令由 telebot 直接交给命令处理器，不再经过 OnText；这里补上
	// 与 Processor 命令豁免一致的唯一一条 command 决策日志。
	bot.LogCommandDecision(msg)

	if msg.Chat == nil || msg.Sender == nil {
		return c.Reply(hywUsage)
	}
	if msg.Chat.Type == telebot.ChatPrivate {
		return c.Reply(hywPrivateHint)
	}

	target := msg.ReplyTo
	if target == nil {
		return c.Reply(hywUsage)
	}
	if target.Sender != nil && target.Sender.IsBot {
		return sendHYWReply(c, target, "📒 机器人发送的消息不参与检测，不会记录或触发提醒。")
	}

	content, err := bot.PrepareMessageContent(target, h.dedupSecret, h.names, func(key string) ([]models.ForwardLog, error) {
		return h.repo.ListOccurrenceStamps(msg.Chat.ID, key)
	})
	if err != nil {
		return c.Reply(hywLookupError)
	}
	if content.Key == "" {
		return sendHYWReply(c, target, hywSkipReason(content.SkipDecision))
	}

	record, found, err := h.repo.FindRecordByKey(msg.Chat.ID, content.Key)
	if err != nil {
		return c.Reply(hywLookupError)
	}
	if !found {
		return sendHYWReply(c, target, hywNotRecorded)
	}

	logs, err := h.repo.ListRecordLogs(record.ID)
	if err != nil {
		return c.Reply(hywLookupError)
	}
	if !hywTargetRecorded(record, logs, target.ID) {
		return sendHYWReply(c, target, hywNotThisMsg)
	}

	return sendHYWReply(c, target, formatHYWLookup(record, logs, target, h.now(), h.statsLoc))
}

func sendHYWReply(c telebot.Context, target *telebot.Message, text string) error {
	return c.Send(text, &telebot.SendOptions{
		ReplyTo:           target,
		AllowWithoutReply: true,
	})
}

func hywSkipReason(decision string) string {
	switch decision {
	case bot.DecisionBotIgnored:
		return "📒 机器人发送的消息不参与检测，不会记录或触发提醒。"
	case bot.DecisionCommand:
		return "📒 命令消息不参与检测，不会记录或触发提醒。"
	case bot.DecisionMentionOnly:
		return "📒 仅含 @ 提及的消息不参与检测，不会记录或触发提醒。"
	case bot.DecisionShortTextSkipped:
		return "📒 有效文本长度未达到检测下限（或仅含表情与符号），不会记录或触发提醒。"
	case bot.DecisionRepeatedCharSkipped:
		return "📒 单字符重复消息不参与检测，不会记录或触发提醒。"
	case bot.DecisionNoContent:
		return "📒 该消息不包含可供检测的有效内容，不会记录或触发提醒。"
	case bot.DecisionUnsupportedType:
		return "📒 该类型消息（如贴纸、GIF 动图、音频等）不参与检测，不会记录或触发提醒。"
	case bot.DecisionCitationSkipped:
		return "📒 该消息属于本群已记录内容的再次转发，或与所回复消息内容一致，已豁免检测，不会记录或触发提醒。"
	default:
		return "📒 该消息不参与检测，不会记录或触发提醒。"
	}
}

func hywTargetRecorded(record *models.ForwardRecord, logs []models.ForwardLog, targetMsgID int) bool {
	if record.FirstTargetMsgID == targetMsgID {
		return true
	}
	if record.LastOccurrenceMsgID != nil && *record.LastOccurrenceMsgID == targetMsgID {
		return true
	}
	for _, log := range logs {
		if log.TargetMsgID == targetMsgID {
			return true
		}
	}
	return false
}

func formatHYWLookup(record *models.ForwardRecord, logs []models.ForwardLog, target *telebot.Message, now time.Time, loc *time.Location) string {
	firstAt := record.CreatedAt
	latestAt := record.UpdatedAt
	if len(logs) > 0 {
		if firstAt.IsZero() {
			firstAt = logs[0].CreatedAt
		}
		// 流水时间就是出现时间，优先于记录的 UpdatedAt（后者可能被配对回滚更新）。
		if !logs[len(logs)-1].CreatedAt.IsZero() {
			latestAt = logs[len(logs)-1].CreatedAt
		}
	}
	first := bot.FormatShortTime(firstAt, now, loc)
	latest := bot.FormatShortTime(latestAt, now, loc)
	if first == "" {
		first = "未知"
	}
	if latest == "" {
		latest = "未知"
	}

	var sb strings.Builder
	sb.WriteString("📒 查询结果：已记录\n")
	fmt.Fprintf(&sb, "• 累计出现：%d 次（含首次出现）\n", record.ForwardCount)
	fmt.Fprintf(&sb, "• 时间范围：首次 %s，最近 %s\n", first, latest)
	fmt.Fprintf(&sb, "• 提醒状态：%s", deriveHYWDecision(record, logs, target.ID))
	return sb.String()
}

// deriveHYWDecision 只使用库中确实存在的证据推导，不臆造每条消息的决策：
//   - 首次出现一定是 paired_silent；
//   - 能找到上一条流水且消息 ID 差 ≤5 时，是 adjacent_repeat_exempt；
//   - 其余情况只有“最新一次 + 当前已无待配对”能确定为 alerted；
//   - 冷却抑制、发送失败和后续配对会让中间消息的决策无法从流水唯一还原。
func deriveHYWDecision(record *models.ForwardRecord, logs []models.ForwardLog, targetMsgID int) string {
	if record.FirstTargetMsgID == targetMsgID {
		return "此条为首次出现，仅作记录，未发送提醒。"
	}

	index := -1
	for i := range logs {
		if logs[i].TargetMsgID == targetMsgID {
			index = i
			break
		}
	}
	if index < 0 {
		return "此条消息的单次流水记录已不存在，无法确认当时是否发送提醒。"
	}
	if index == 0 {
		return "更早的流水记录已清理，无法确认此次是否发送提醒。"
	}
	prev := logs[index-1]
	curr := logs[index]
	if bot.IsAdjacentRepeat(prev.TargetMsgID, targetMsgID, prev.MessageUnix, curr.MessageUnix, prev.CreatedAt, curr.CreatedAt) {
		return "与前一次出现间隔过近（属于连续重复），仅作计数，未发送提醒。"
	}

	isLatest := false
	if record.LastOccurrenceMsgID != nil {
		isLatest = *record.LastOccurrenceMsgID == targetMsgID
	} else if len(logs) > 0 {
		isLatest = logs[len(logs)-1].TargetMsgID == targetMsgID
	}
	if !isLatest {
		return "此后该内容再次出现，根据现有记录无法确认此次是否发送提醒。"
	}
	if hywEffectivePending(record) {
		return "根据现有记录无法确认此次是否发送提醒（可能处于静默记录轮次、被冷却间隔抑制，或发送时出现异常）。"
	}
	return "此次已发送提醒。"
}

func hywEffectivePending(record *models.ForwardRecord) bool {
	if record.PendingPair != nil {
		return *record.PendingPair
	}
	return record.ForwardCount%2 == 1
}
