package bot

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/policy"
)

func logDecision(logger *slog.Logger, msg *telebot.Message, content MessageContent, decision policy.Decision) {
	if decision == "" {
		decision = DecisionProcessingError
	}
	var chatID int64
	var messageID int
	var userID int64
	if msg != nil {
		messageID = msg.ID
		if msg.Chat != nil {
			chatID = msg.Chat.ID
		}
		if msg.Sender != nil {
			userID = msg.Sender.ID
		}
	}

	kind := payloadType(msg, content.Kind)
	attrs := []any{
		"chat_id", chatID,
		"message_id", messageID,
		"msg_type", kind,
		"decision", decision,
		"user_id", userID,
	}
	// document / animation 的 MIME 只来自 Telegram 元数据，不读取文件内容。
	// 即使 MIME 为空也输出字段，便于区分“没有带 MIME”和“旧版本没有记录”。
	if msg != nil && (msg.Animation != nil || msg.Document != nil) {
		attrs = append(attrs, "mime_type", messageMIMEType(msg))
	}
	// Origin 存在时记录来源类型与原发送时间，便于排查转发为什么被或没有被豁免。
	// 只写类型和 Unix 秒，不写姓名或消息内容。
	if msg != nil && msg.Origin != nil {
		attrs = append(attrs,
			"origin_type", msg.Origin.Type,
			"origin_date", msg.Origin.DateUnixtime,
		)
	}
	if content.CitationReason != "" {
		attrs = append(attrs, "reason", content.CitationReason)
	}
	if content.Hash != "" {
		attrs = append(attrs, "key_hash", content.Hash)
	}
	// no_content / unsupported_type 说明消息字段没能产生可检测内容。
	// 记录非空的顶层字段名和富文本块类型（不含任何字段值、正文），
	// 便于从线上日志判断是字段缺失、telebot 未解析，还是确实没有内容。
	if decision == DecisionNoContent || decision == DecisionUnsupportedType {
		fields := messagePresentFields(msg)
		if fields == nil {
			fields = []string{}
		}
		attrs = append(attrs, "present_fields", fields)
		if types := messageRichBlockTypes(msg); len(types) > 0 {
			attrs = append(attrs, "rich_block_types", types)
		}
	}
	logger.Info("dedup decision", attrs...)
}

// LogCommandDecision 为不经过 Processor 的已注册命令补上同一条决策日志。
// telebot 会把已注册命令直接交给命令处理器，不再经过 OnText；/hyw 用它保证
// 命令消息仍然只有一条 DecisionCommand，且不写入任何去重数据。
func LogCommandDecision(msg *telebot.Message) {
	logDecision(slog.Default(), msg, MessageContent{}, DecisionCommand)
}

func payloadType(msg *telebot.Message, kind string) string {
	if msg == nil {
		return "unknown"
	}
	if isChannelForward(msg) {
		return "channel_forward"
	}
	// 实际走链接键的消息（纯链接或“短评 + 链接”）优先于 rich_message，
	// 使 msg_type 与内容键类型保持一致；含长文本的富文本仍记为 rich_message。
	if kind == "link" {
		return "link"
	}
	if msg.RichMessage != nil {
		return "rich_message"
	}
	switch {
	case msg.Photo != nil:
		return "photo"
	case msg.Video != nil:
		return "video"
	case msg.Animation != nil:
		return "animation"
	case msg.Document != nil:
		return "document"
	case msg.Audio != nil:
		return "audio"
	case msg.Sticker != nil:
		return "sticker"
	case msg.Voice != nil:
		return "voice"
	case msg.Location != nil:
		return "location"
	case msg.Contact != nil:
		return "contact"
	case msg.Text != "":
		return "text"
	case msg.Caption != "":
		return "caption"
	default:
		return "unknown"
	}
}

// messageMIMEType 返回 document / animation 的 MIME，供决策日志排查。
// Animation 优先于 Document，与 messageType 的优先级一致；Animation 没有
// MIME 时回退到 Document，避免同时带两个字段的 GIF 丢失唯一可用的信息。
func messageMIMEType(msg *telebot.Message) string {
	if msg == nil {
		return ""
	}
	if msg.Animation != nil {
		if mime := strings.TrimSpace(msg.Animation.MIME); mime != "" {
			return mime
		}
	}
	if msg.Document != nil {
		return strings.TrimSpace(msg.Document.MIME)
	}
	return ""
}

// contentKeyHash 生成可安全写入日志的键指纹。
// 文本键和链接键本身就是 HMAC-SHA256，直接取十六进制结果前 8 位；
// 媒体/频道键包含 file_unique_id 或原频道 ID，不能明文输出，因此用
// DEDUP_SECRET 再做一次 HMAC-SHA256，同样只取前 8 位。没有内容键时返回空。
func contentKeyHash(secret, key string) string {
	if key == "" {
		return ""
	}
	if strings.HasPrefix(key, textContentKeyPrefix) {
		sum := strings.TrimPrefix(key, textContentKeyPrefix)
		if len(sum) >= 8 {
			return sum[:8]
		}
	}
	if strings.HasPrefix(key, linkContentKeyPrefix) {
		sum := strings.TrimPrefix(key, linkContentKeyPrefix)
		if len(sum) >= 8 {
			return sum[:8]
		}
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(key))
	return hex.EncodeToString(mac.Sum(nil))[:8]
}

// fallbackDecision 处理没有命中任何检测分支的消息。
func fallbackDecision(msg *telebot.Message) string {
	if msg == nil {
		return DecisionNoMessage
	}
	if messageHasContent(msg) {
		return DecisionUnsupportedType
	}
	return DecisionNoContent
}

func messageHasContent(msg *telebot.Message) bool {
	if msg == nil {
		return false
	}
	return strings.TrimSpace(msg.Text) != "" || strings.TrimSpace(msg.Caption) != "" || msg.RichMessage != nil ||
		msg.Photo != nil || msg.Video != nil || msg.Animation != nil || msg.Document != nil ||
		msg.Audio != nil || msg.Sticker != nil || msg.Voice != nil ||
		msg.Location != nil || msg.Contact != nil
}
