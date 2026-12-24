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
	return c.Reply(&telebot.InputRichMessage{HTML: formatPrivacy(h.retentionDays)})
}

func formatPrivacy(retentionDays int) string {
	return fmt.Sprintf(`<h2>🔒 隐私与数据说明</h2>
<p>记录保留 <mark>%d 天</mark>。不保存原文或原始链接，也不下载或保存媒体内容及文件下载链接。</p>
<details><summary>哪些信息会入库？</summary>
<ul>
<li>文本和纯链接只保存归一化后的 <code>HMAC-SHA256</code> 摘要。</li>
<li>图片、视频和文件只保存 Telegram 的 <code>file_unique_id</code>。</li>
<li>保存群聊 ID、用户 ID、消息 ID 和发送时间（Unix 秒），用于识别本群转发。频道转发还会记录原频道 ID 和原消息 ID。</li>
<li>保存成员的重复发送记录、提醒发送成功的时间或未提醒的原因、群聊配置、忽略名单和相关时间戳。</li>
<li>GIF 动图、贴纸、音频和命令等豁免内容不入库。</li>
</ul></details>
<details><summary>为什么能看到我的名字？</summary>
<p>用户姓名与用户名（<code>username</code>）不入库。展示姓名时会按需向 Telegram 查询，查不到时显示“用户 &lt;ID&gt;”。</p>
<p>仅在旧记录缺少发送时间时，为识别本群转发，才可能查询原作者是否仍在群内及其当前显示名。查询结果只缓存在当前进程的内存中。</p>
</details>
<h3>何时清理？</h3>
<p>启动时及此后每 24 小时清理过期记录。保留期由 <code>DATA_RETENTION_DAYS</code> 设置。</p>
<footer>排行榜与 /mars_me 中的“累计”仅统计保留期内成功发出的提醒次数。</footer>`, retentionDays)
}
