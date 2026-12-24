package bot

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"gopkg.in/telebot.v4"
)

// textContentKeyPrefix 让文本键可以与 v1 原始文本哈希区分，也方便日志提取短指纹。
const textContentKeyPrefix = "text:v2:"

// channelForwardKey 优先读取新版 forward_origin，再回退旧版 forward_from_chat。
// 只有频道来源使用原帖 ID；用户/群组来源没有可用的原消息 ID，按内容去重。
func channelForwardKey(msg *telebot.Message) (string, bool) {
	if msg == nil {
		return "", false
	}
	if msg.Origin != nil && msg.Origin.Type == "channel" && msg.Origin.Chat != nil {
		return fmt.Sprintf("channel:%d:%d", msg.Origin.Chat.ID, msg.Origin.MessageID), true
	}
	if msg.OriginalChat != nil && msg.OriginalChat.Type == telebot.ChatChannel {
		return fmt.Sprintf("channel:%d:%d", msg.OriginalChat.ID, msg.OriginalMessageID), true
	}
	return "", false
}

func isChannelForward(msg *telebot.Message) bool {
	_, ok := channelForwardKey(msg)
	return ok
}

// mediaContentKey 返回去重键和提醒文案里的名词。名词只影响展示，不参与去重。
// 图片取最大尺寸（telebot 已选择）的 file_unique_id；视频、文件直接取其
// file_unique_id。GIF 动图在调用本函数前已经豁免，不会走到这里。不下载文件，
// 也不保存文件内容。频道转发的媒体走频道分支；其他转发与手打媒体使用同一个
// 内容键。本群来源的转发在得到键之后再跳过，不入库。
func mediaContentKey(msg *telebot.Message) (key, subject string, ok bool) {
	switch {
	case msg.Photo != nil && msg.Photo.UniqueID != "":
		return "media:photo:" + msg.Photo.UniqueID, "该图片", true
	case msg.Video != nil && msg.Video.UniqueID != "":
		return "media:video:" + msg.Video.UniqueID, "该视频", true
	case msg.Document != nil && msg.Document.UniqueID != "":
		return "media:document:" + msg.Document.UniqueID, "该文件", true
	}
	return "", "", false
}

// textContentKey 生成带密钥的文本内容键。
// text 必须是 textnorm.Normalize 的结果；只存储 HMAC-SHA256 十六进制结果，不存储原文。
// v2 前缀用于区分旧版原始文本哈希，升级后旧 key 不再与新 key 匹配。
func textContentKey(secret, text string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(text))
	return textContentKeyPrefix + hex.EncodeToString(mac.Sum(nil))
}
