package bot

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/logger"
	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/names"
	"mars-rescue-bot/internal/repo"
)

// AdjacentRepeatGap 是同一内容连续刷屏的 message_id 间隔阈值。
// AdjacentRepeatWindow 是同一内容连续刷屏的时间窗口阈值。
// 只有两次出现的消息 ID 相差不超过 AdjacentRepeatGap 且时间差不超过 AdjacentRepeatWindow 时，
// 才视为同一波连续重复：只计数，不提醒。
const (
	AdjacentRepeatGap    = 5
	AdjacentRepeatWindow = 3 * time.Minute
)

// textContentKeyPrefix 让文本键可以与 v1 原始文本哈希区分，也方便日志提取短指纹。
const textContentKeyPrefix = "text:v2:"

// Processor 处理群内重复内容检测与回复。
// 配对规则：同一 (群, 内容键) 的出现按顺序两两配对。第 1、3、5… 次只记录，
// 第 2、4、6… 次与上一次组成一对并发送火星提醒。
// 同一波连续刷屏（消息 ID 相差不超过 AdjacentRepeatGap）只计数，不提醒，
// 也不消耗配对位置。
type Processor struct {
	repo                 *repo.Repo
	cooldown             *Cooldown
	albums               *AlbumTracker
	names                *names.Resolver
	statsLoc             *time.Location
	dedupSecret          string
	maxAttempts          int
	sleep                func(time.Duration)
	now                  func() time.Time
	adjacentRepeatGap    int
	adjacentRepeatWindow time.Duration
	logger               *slog.Logger
}

func NewProcessor(r *repo.Repo, dedupSecret string, nameResolver *names.Resolver, statsLoc *time.Location) *Processor {
	if nameResolver == nil {
		nameResolver = names.New(nil)
	}
	if statsLoc == nil {
		statsLoc = time.UTC
	}
	return &Processor{
		repo:                 r,
		cooldown:             NewCooldown(),
		albums:               NewAlbumTracker(),
		names:                nameResolver,
		statsLoc:             statsLoc,
		dedupSecret:          dedupSecret,
		maxAttempts:          maxReplyAttempts,
		sleep:                time.Sleep,
		now:                  time.Now,
		adjacentRepeatGap:    AdjacentRepeatGap,
		adjacentRepeatWindow: AdjacentRepeatWindow,
		logger:               slog.Default(),
	}
}

func (p *Processor) currentTime() time.Time {
	if p != nil && p.now != nil {
		return p.now()
	}
	return time.Now()
}

// Handle 是 telebot 的处理器入口。
func (p *Processor) Handle(c telebot.Context) error {
	msg := c.Message()
	traceID := logger.TraceIDFromContext(c)
	return p.ProcessMessage(msg, traceID, func(text string) error {
		return sendReplyWithRetry(func() error {
			return c.Reply(text, telebot.ModeHTML, telebot.NoPreview)
		}, p.maxAttempts, p.sleep)
	})
}

// ProcessMessage 执行去重与回复逻辑。
// reply 由调用方提供，便于在纯 Go 测试中捕获输出。
func (p *Processor) ProcessMessage(msg *telebot.Message, traceID string, reply func(string) error) error {
	return p.processMessage(msg, traceID, reply)
}

func (p *Processor) processMessage(msg *telebot.Message, traceID string, reply func(string) error) error {
	rec := newDecisionRecorder(p.logger, p.dedupSecret, msg)
	defer rec.log()

	if msg == nil {
		rec.set(DecisionNoMessage)
		return nil
	}
	if msg.Chat == nil {
		rec.set(DecisionNoChat)
		return nil
	}
	if msg.Chat.Type == telebot.ChatPrivate {
		rec.set(DecisionPrivateChat)
		return nil
	}
	// 匿名管理员或频道发言可能没有 Sender，后续逻辑依赖其身份，安全跳过。
	if msg.Sender == nil {
		slog.Debug("skip message without sender", "chat_id", msg.Chat.ID)
		rec.set(DecisionNoSender)
		return nil
	}
	// 机器人（包括本 bot）自己发送的消息不参与去重，避免互相触发。
	if msg.Sender.IsBot {
		rec.set(DecisionBotIgnored)
		return nil
	}
	p.names.Observe(msg.Sender)

	settings, err := p.repo.GetChatSettings(msg.Chat.ID)
	if err != nil {
		rec.set(DecisionProcessingError)
		return err
	}
	if !settings.Enabled {
		slog.Debug("chat disabled, skip", "chat_id", msg.Chat.ID)
		rec.set(DecisionDisabledChat)
		return nil
	}

	ignored, err := p.repo.IsIgnored(msg.Chat.ID, msg.Sender.ID)
	if err != nil {
		rec.set(DecisionProcessingError)
		return err
	}
	if ignored {
		slog.Debug("sender ignored, skip", "chat_id", msg.Chat.ID, "user_id", msg.Sender.ID)
		rec.set(DecisionIgnoredUser)
		return nil
	}

	content, err := PrepareMessageContent(msg, p.dedupSecret, p.names, func(key string) ([]models.ForwardLog, error) {
		return p.repo.ListOccurrenceStamps(msg.Chat.ID, key)
	})
	if err != nil {
		rec.set(DecisionProcessingError)
		return err
	}
	rec.setReason(content.CitationReason)
	if content.Key == "" {
		if content.SkipDecision != "" {
			rec.set(content.SkipDecision)
		} else {
			rec.set(fallbackDecision(msg))
		}
		return nil
	}

	event, err := p.logOccurrence(msg, content.Key, content.Kind, rec)
	if err != nil {
		rec.set(DecisionProcessingError)
		return err
	}
	if event == nil {
		return nil
	}
	event.mediaSubject = content.MediaSubject
	return p.emitReply(msg, event, settings, traceID, reply, rec)
}

type duplicateEvent struct {
	record *models.ForwardRecord
	kind   string
	// mediaSubject 是媒体提醒里的名词（这张图、这段视频…），只影响文案。
	mediaSubject string
	sender       *telebot.User
	// seq 是本次出现后的 forward_count，用于提醒发送失败时条件回滚配对状态。
	seq int64
}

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

// logOccurrence 写入本次出现并在需要时返回提醒事件。
func (p *Processor) logOccurrence(msg *telebot.Message, key, kind string, rec *decisionRecorder) (*duplicateEvent, error) {
	rec.setKey(key)

	record, isNew, err := p.repo.FindOrCreateRecord(msg.Chat.ID, key, msg.ID, msg.Sender.ID, messageUnix(msg))
	if err != nil {
		return nil, err
	}
	if isNew {
		rec.set(DecisionPairedSilent)
		return nil, nil
	}

	// 决策 1：不区分发送者，自己重复发也计入配对并提醒。
	decision, err := p.repo.DecideAndLog(record, msg.ID, msg.Sender.ID, p.adjacentRepeatGap, p.adjacentRepeatWindow, messageUnix(msg), p.currentTime())
	if err != nil {
		return nil, err
	}
	if decision.DuplicateDelivery {
		rec.set(DecisionDuplicateDelivery)
		return nil, nil
	}
	if !decision.Alert {
		if decision.Adjacent {
			rec.set(DecisionAdjacentRepeatExempt)
		} else {
			rec.set(DecisionPairedSilent)
		}
		return nil, nil
	}
	return &duplicateEvent{record: record, kind: kind, sender: msg.Sender, seq: decision.Seq}, nil
}

func (p *Processor) emitReply(msg *telebot.Message, event *duplicateEvent, settings *models.ChatSettings, traceID string, reply func(string) error, rec *decisionRecorder) error {
	// 同一相册（media_group_id）内的后续媒体如果在本条之后也完成配对，
	// 由于该相册刚刚已经发出过一次提醒，这里直接抑制，不再回滚配对状态。
	if msg.AlbumID != "" && p.albums != nil && p.albums.Seen(msg.Chat.ID, msg.AlbumID) {
		rec.set(DecisionAlbumAlertSuppressed)
		slog.Info("reply suppressed by album deduplication",
			"trace_id", traceID,
			"chat_id", msg.Chat.ID,
			"album_id", msg.AlbumID,
		)
		return nil
	}

	// 配对状态已在 DecideAndLog 中随计数一起原子翻转。但“取消配对”只在提醒
	// 真正发出后才成立：冷却抑制或发送失败时都要回滚，否则这一对会被静默吞掉。
	cooldown := time.Duration(settings.CooldownSeconds) * time.Second
	if !p.cooldown.Allow(msg.Chat.ID, cooldown) {
		rec.set(DecisionCooldownSuppressed)
		slog.Info("reply suppressed by cooldown",
			"trace_id", traceID,
			"chat_id", msg.Chat.ID,
			"cooldown_seconds", settings.CooldownSeconds,
		)
		if err := p.repo.RevertPairClaim(event.record, event.seq); err != nil {
			slog.Error("revert pair claim after cooldown failed",
				"trace_id", traceID,
				"chat_id", msg.Chat.ID,
				"error", err,
			)
		}
		return nil
	}

	text := p.formatDuplicate(msg.Chat, event, settings.MentionEnabled)
	if err := reply(text); err != nil {
		rec.set(DecisionSendFailedRolledBack)
		slog.Error("send reply failed", "trace_id", traceID, "chat_id", msg.Chat.ID, "error", err)
		// 发送失败（例如 429 重试耗尽）不算配对成功，恢复待配对状态，
		// 让后续出现仍有机会重新提醒；条件回滚保证不会覆盖并发推进的新状态。
		if rbErr := p.repo.RevertPairClaim(event.record, event.seq); rbErr != nil {
			slog.Error("revert pair claim after send failure failed",
				"trace_id", traceID,
				"chat_id", msg.Chat.ID,
				"error", rbErr,
			)
		}
		return err
	}
	rec.set(DecisionAlerted)
	if msg.AlbumID != "" && p.albums != nil {
		p.albums.Mark(msg.Chat.ID, msg.AlbumID)
	}
	// Delivery already succeeded. Never release the pair or retry the reply here.
	if err := p.repo.MarkAlertSent(event.record.ID, msg.ID, p.currentTime()); err != nil {
		slog.Error("record sent alert failed", "trace_id", traceID, "record_id", event.record.ID, "message_id", msg.ID, "error", err)
		return err
	}
	return nil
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

// IsAdjacentRepeat 报告当前出现是否与前一条流水构成连续刷屏豁免：
// 两条不同消息的 ID 之差绝对值须落在 [1, AdjacentRepeatGap] 内，且在存在时间信息时
// 时间差绝对值不超过 AdjacentRepeatWindow（以兼容并发乱序到达）。
func IsAdjacentRepeat(prevMsgID, currMsgID int, prevUnix, currUnix *int64, prevAt, currAt time.Time) bool {
	delta := currMsgID - prevMsgID
	if delta < 0 {
		delta = -delta
	}
	if delta == 0 || delta > AdjacentRepeatGap {
		return false
	}
	if prevUnix != nil && *prevUnix > 0 && currUnix != nil && *currUnix > 0 {
		diff := time.Duration(*currUnix-*prevUnix) * time.Second
		if diff < 0 {
			diff = -diff
		}
		return diff <= AdjacentRepeatWindow
	}
	if !prevAt.IsZero() && !currAt.IsZero() {
		diff := currAt.Sub(prevAt)
		if diff < 0 {
			diff = -diff
		}
		return diff <= AdjacentRepeatWindow
	}
	return true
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

// textContentKey 生成带密钥的文本内容键。
// text 必须是 textnorm.Normalize 的结果；只存储 HMAC-SHA256 十六进制结果，不存储原文。
// v2 前缀用于区分旧版原始文本哈希，升级后旧 key 不再与新 key 匹配。
func textContentKey(secret, text string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(text))
	return textContentKeyPrefix + hex.EncodeToString(mac.Sum(nil))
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
