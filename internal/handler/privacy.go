package handler

import (
	"fmt"
	"log/slog"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/logger"
)

func (h *CommandHandler) handlePrivacy(c telebot.Context) error {
	msg := c.Message()
	if msg == nil || msg.Chat == nil {
		return nil
	}
	if msg.Chat.Type == telebot.ChatPrivate {
		return c.Reply("此命令仅支持在群聊中使用。")
	}
	slog.Info("处理 /mars_privacy 命令",
		"trace_id", logger.TraceIDFromContext(c),
		"chat_id", msg.Chat.ID,
	)
	return c.Reply(formatPrivacy(h.retentionDays), telebot.ModeHTML)
}

func formatPrivacy(retentionDays int) string {
	return fmt.Sprintf(`🔒 <b>隐私与数据说明</b>

<b>一、保存的数据</b>
• <b>文本与纯链接</b>：仅保存归一化后的 HMAC-SHA256 摘要，不保存原文或原始链接。
• <b>图片、视频与文件</b>：仅保存 Telegram 提供的 <code>file_unique_id</code>，不下载或存储文件内容。
• <b>标识与时间</b>：群聊 ID、用户 ID、消息 ID、消息发送时间（Unix 秒，用于判定本群消息的再次转发），以及频道转发的原频道 ID 与原消息 ID。
• <b>统计与配置</b>：成员用户 ID 对应的重复发送记录、群聊配置、忽略名单及相关时间戳。

<b>二、不保存的数据</b>
• 消息正文、链接原文、媒体文件内容及文件下载链接。
• 用户姓名与用户名（<code>username</code>）。
• GIF 动图、贴纸、音频与命令等豁免内容（不记录、不入库）。

<b>三、姓名展示与实时查询</b>
• 成员姓名仅缓存在当前进程内存中，不写入数据库；展示时按需向 Telegram 查询，查询失败时显示为“用户 &lt;ID&gt;”。
• 仅针对历史遗留且缺少发送时间的旧记录，在判定本群转发时可能向 Telegram 查询原作者是否仍在群内及其当前显示名，查询结果同样仅保留在内存中。

<b>四、数据保留与清理</b>
• 默认保留期为 <b>%d 天</b>（可通过环境变量 <code>DATA_RETENTION_DAYS</code> 配置）。
• 机器人启动时及此后每 24 小时自动清理超过保留期的记录。
• 排行榜与 /mars_me 中的“累计”数据仅统计保留期内的重复发送次数。`, retentionDays)
}
