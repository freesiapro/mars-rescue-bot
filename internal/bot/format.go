package bot

import (
	"fmt"
	"html"
	"strings"
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/names"
)

type duplicateEvent struct {
	record *models.ForwardRecord
	kind   string
	// mediaSubject 是媒体提醒里的名词（这张图、这段视频…），只影响文案。
	mediaSubject string
	sender       *telebot.User
}

func (p *Processor) formatDuplicate(chat *telebot.Chat, event *duplicateEvent, mention bool) string {
	who := formatDisplayName(event.sender)
	if mention && event.sender != nil {
		who = fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, event.sender.ID, who)
	}

	firstID := event.record.FirstSenderID
	subject := html.EscapeString(event.subject())
	title := "星际延迟提醒"
	if firstID <= 0 {
		return fmt.Sprintf("<b>🚨 火星救援｜%s</b> · %s\n%s早已在本群登陆，首发档案已不可考。", title, who, subject)
	}

	when := ""
	if firstSeen := p.formatFirstSeen(event.record.CreatedAt); firstSeen != "" {
		when = "于 <code>" + firstSeen + "</code> "
	}
	var body string
	if event.sender != nil && event.sender.ID == firstID {
		title = "火星回声提醒"
		body = "您已" + when + "发送过" + subject
	} else {
		first := memberNameHTML(p.names, chat, firstID)
		body = fmt.Sprintf("%s由 <b>%s</b> %s首发", subject, first, when)
	}
	if link, ok := messageLink(chat, event.record.FirstTargetMsgID); ok {
		body += fmt.Sprintf(` · <a href="%s">定位原消息</a>`, html.EscapeString(link))
	} else {
		body += "。"
	}
	return fmt.Sprintf("<b>🚨 火星救援｜%s</b> · %s\n%s", title, who, body)
}

// formatFirstSeen 返回提醒里的短时间：当天只显示时:分，其他日期显示月-日 时:分。
func (p *Processor) formatFirstSeen(t time.Time) string {
	now := time.Now()
	if p.now != nil {
		now = p.now()
	}
	return FormatShortTime(t, now, p.statsLoc)
}

// FormatShortTime 统一提醒与 /hyw 查询使用的时间格式。
func FormatShortTime(t, now time.Time, loc *time.Location) string {
	if t.IsZero() {
		return ""
	}
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	nowLocal := now.In(loc)
	if local.Year() == nowLocal.Year() && local.Month() == nowLocal.Month() && local.Day() == nowLocal.Day() {
		return local.Format("15:04")
	}
	return local.Format("01-02 15:04")
}

// subject 是提醒正文里的名词，必须与检测方式一致：
// 文本被归一化后比较，媒体按 file_unique_id 去重，频道转发按原帖识别。
func (e *duplicateEvent) subject() string {
	switch e.kind {
	case "channel":
		return "该频道转发"
	case "link":
		return "该链接"
	case "media":
		if e.mediaSubject != "" {
			return e.mediaSubject
		}
		return "该媒体"
	default:
		return "该内容"
	}
}

// messageLink 生成消息链接。
// 公开群使用 t.me/<username>/<msg_id>；私有超级群使用
// t.me/c/<去掉 -100 后的内部 ID>/<msg_id>；普通群无法生成可用链接。
func messageLink(chat *telebot.Chat, messageID int) (string, bool) {
	if chat == nil || messageID <= 0 {
		return "", false
	}
	if chat.Username != "" {
		return fmt.Sprintf("https://t.me/%s/%d", chat.Username, messageID), true
	}
	if chat.Type != telebot.ChatSuperGroup && chat.Type != telebot.ChatChannel {
		return "", false
	}
	if chat.ID >= -1000000000000 {
		return "", false
	}
	internalID := -chat.ID - 1000000000000
	if internalID <= 0 {
		return "", false
	}
	return fmt.Sprintf("https://t.me/c/%d/%d", internalID, messageID), true
}

func singleLineHTML(text string) string {
	return html.EscapeString(strings.Join(strings.Fields(text), " "))
}

func formatDisplayName(user *telebot.User) string {
	if user != nil {
		if name := singleLineHTML(user.FirstName); name != "" {
			return name
		}
		if name := singleLineHTML(user.Username); name != "" {
			return name
		}
	}
	return "该成员"
}

func memberNameHTML(resolver *names.Resolver, chat *telebot.Chat, id int64) string {
	if name := singleLineHTML(resolver.Name(chat, id)); name != "" {
		return name
	}
	return fmt.Sprintf("用户 %d", id)
}

func FormatRankList(stats []models.UserStats, chat *telebot.Chat, chatTitle, periodLabel string, resolver *names.Resolver) string {
	period := singleLineHTML(periodLabel)
	if period == "" {
		period = "本周"
	}
	if len(stats) == 0 {
		return fmt.Sprintf("<p>📡 %s暂无提醒记录。</p><footer>仅统计升级后成功发出的提醒。</footer>", period)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "<h3>🏆 火星驻留榜（%s）</h3>", period)
	fmt.Fprintf(&sb, "<p>%s</p><table compact>", singleLineHTML(chatTitle))
	medals := [...]string{"🥇", "🥈", "🥉"}
	for i, stat := range stats {
		rank := fmt.Sprintf("%d.", i+1)
		if i < len(medals) {
			rank = medals[i]
		}
		name := memberNameHTML(resolver, chat, stat.UserID)
		count := fmt.Sprintf("%d 次", stat.RescueCount)
		if stat.RescueCount == stats[0].RescueCount {
			count = "<mark>" + count + "</mark>"
		}
		fmt.Fprintf(&sb, `<tr><td>%s %s</td><td align="right">%s</td></tr>`, rank, name, count)
	}
	sb.WriteString("</table><footer>按本群成功发出的提醒次数排名。</footer>")
	return sb.String()
}

// FormatUserStats shows confirmed alerts in this chat.
func FormatUserStats(weekCount, monthCount, totalCount int64, last time.Time, loc *time.Location) string {
	if totalCount == 0 {
		return "<p>📡 您在本群暂无提醒记录。</p><footer>仅统计升级后成功发出的提醒。</footer>"
	}
	if loc == nil {
		loc = time.UTC
	}
	lastText := "未知"
	if !last.IsZero() {
		lastText = last.In(loc).Format("2006-01-02 15:04")
	}
	return fmt.Sprintf(`<h3>🛰 个人火星档案</h3>
<p>本周收到提醒 <mark>%d 次</mark><br>本月 <b>%d 次</b> · 累计 <b>%d 次</b></p>
<footer>最近一次提醒 · %s<br>仅统计本群成功发出的提醒。</footer>`, weekCount, monthCount, totalCount, lastText)
}
