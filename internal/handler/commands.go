package handler

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/bot"
	"mars-rescue-bot/internal/config"
	"mars-rescue-bot/internal/logger"
	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/names"
	"mars-rescue-bot/internal/repo"
)

type CommandHandler struct {
	repo          *repo.Repo
	admins        *AdminChecker
	names         *names.Resolver
	now           func() time.Time
	statsLoc      *time.Location
	retentionDays int
	dedupSecret   string
}

func NewCommandHandler(r *repo.Repo, admins *AdminChecker, resolver *names.Resolver, dedupSecret string) *CommandHandler {
	if resolver == nil {
		resolver = names.New(nil)
	}
	retentionDays := config.DataRetentionDays
	if retentionDays <= 0 {
		retentionDays = config.DefaultDataRetentionDays
	}
	return &CommandHandler{
		repo:          r,
		admins:        admins,
		names:         resolver,
		now:           time.Now,
		statsLoc:      config.StatsLocation(),
		retentionDays: retentionDays,
		dedupSecret:   dedupSecret,
	}
}

func (h *CommandHandler) Register(bot *telebot.Bot) {
	bot.Handle("/start", h.handleStart)
	bot.Handle("/hyw", h.handleHYW)
	bot.Handle("/changelog", h.handleChangelog)
	bot.Handle("/mars_rank", h.handleRank)
	bot.Handle("/mars_me", h.handleMe)
	bot.Handle("/mars_privacy", h.handlePrivacy)
	bot.Handle("/mars_off", h.handleOff)
	bot.Handle("/mars_on", h.handleOn)
	bot.Handle("/mars_status", h.handleStatus)
	bot.Handle("/mars_ignore", h.handleIgnore)
	bot.Handle("/mars_unignore", h.handleUnignore)
	bot.Handle("/mars_ignore_list", h.handleIgnoreList)
	bot.Handle("/mars_cooldown", h.handleCooldown)
	bot.Handle("/mars_mention", h.handleMention)
}

func (h *CommandHandler) handleStart(c telebot.Context) error {
	traceID := logger.TraceIDFromContext(c)
	sender := c.Sender()
	if sender == nil {
		slog.Warn("skip /start without sender", "trace_id", traceID)
		return nil
	}
	slog.Info("处理 /start 命令",
		"trace_id", traceID,
		"user_id", sender.ID,
	)
	return c.Reply(&telebot.InputRichMessage{HTML: startMessage})
}

func (h *CommandHandler) handleRank(c telebot.Context) error {
	traceID := logger.TraceIDFromContext(c)
	msg := c.Message()
	if msg == nil || msg.Chat == nil {
		slog.Debug("skip /mars_rank without message", "trace_id", traceID)
		return nil
	}
	if msg.Sender == nil {
		slog.Debug("skip /mars_rank without sender", "trace_id", traceID, "chat_id", msg.Chat.ID)
		return nil
	}

	period, err := parseRankPeriod(c.Args())
	if err != nil {
		return replyUsage(c, err)
	}
	var since time.Time
	switch period {
	case rankPeriodMonth:
		since = monthStart(h.now(), h.statsLoc)
	case rankPeriodAll:
		// 零值表示不限时间。
	default:
		since = weekStart(h.now(), h.statsLoc)
	}

	slog.Info("处理 /mars_rank 命令",
		"trace_id", traceID,
		"chat_id", msg.Chat.ID,
		"user_id", msg.Sender.ID,
		"period", string(period),
	)

	if msg.Chat.Type == telebot.ChatPrivate {
		slog.Debug("私聊中忽略 /mars_rank",
			"trace_id", traceID,
			"user_id", msg.Sender.ID,
		)
		return c.Reply("此命令仅支持在群聊中使用。")
	}

	chatTitle := msg.Chat.Title
	if chatTitle == "" {
		chatTitle = msg.Chat.Username
	}
	if chatTitle == "" {
		chatTitle = "本群"
	}

	stats, err := h.repo.GetTopRescuers(msg.Chat.ID, since, 10)
	if err != nil {
		slog.Error("获取排行榜失败",
			"trace_id", traceID,
			"chat_id", msg.Chat.ID,
			"error", err.Error(),
		)
		return c.Reply("获取排行榜数据失败，请稍后重试。")
	}

	text := bot.FormatRankList(stats, msg.Chat, chatTitle, period.label(), h.names)
	return c.Reply(&telebot.InputRichMessage{HTML: text, SkipEntityDetection: true})
}

func (h *CommandHandler) handleMe(c telebot.Context) error {
	traceID := logger.TraceIDFromContext(c)
	msg := c.Message()
	if msg == nil || msg.Chat == nil || msg.Sender == nil {
		slog.Debug("skip /mars_me without message or sender", "trace_id", traceID)
		return nil
	}
	if msg.Chat.Type == telebot.ChatPrivate {
		return c.Reply("此命令仅支持在群聊中使用。")
	}

	slog.Info("处理 /mars_me 命令",
		"trace_id", traceID,
		"chat_id", msg.Chat.ID,
		"user_id", msg.Sender.ID,
	)

	now := h.now()
	weekCount, err := h.repo.CountUserOccurrences(msg.Chat.ID, msg.Sender.ID, weekStart(now, h.statsLoc))
	if err != nil {
		return h.commandError(c, "读取本周重复发送统计失败", err)
	}
	monthCount, err := h.repo.CountUserOccurrences(msg.Chat.ID, msg.Sender.ID, monthStart(now, h.statsLoc))
	if err != nil {
		return h.commandError(c, "读取本月重复发送统计失败", err)
	}
	totalCount, err := h.repo.CountUserOccurrences(msg.Chat.ID, msg.Sender.ID, time.Time{})
	if err != nil {
		return h.commandError(c, "读取累计重复发送统计失败", err)
	}
	last, _, err := h.repo.LastUserOccurrence(msg.Chat.ID, msg.Sender.ID)
	if err != nil {
		return h.commandError(c, "读取最近发送记录失败", err)
	}

	text := bot.FormatUserStats(weekCount, monthCount, totalCount, last, h.statsLoc)
	return c.Reply(&telebot.InputRichMessage{HTML: text, SkipEntityDetection: true})
}

// --- 群级治理命令（仅管理员/群主） ---

func (h *CommandHandler) handleOff(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	if err := h.repo.SetChatEnabled(msg.Chat.ID, false, msg.Sender.ID); err != nil {
		return h.commandError(c, "关闭本群检测失败", err)
	}
	return c.Reply("💤 <b>本群检测已关闭</b>\n雷达休眠期间，不记录消息，也不发送提醒。\n发送 /mars_on 恢复检测。", telebot.ModeHTML)
}

func (h *CommandHandler) handleOn(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	if err := h.repo.SetChatEnabled(msg.Chat.ID, true, msg.Sender.ID); err != nil {
		return h.commandError(c, "开启本群检测失败", err)
	}
	return c.Reply("📡 <b>本群检测已开启</b>\n火星救援雷达恢复值守。", telebot.ModeHTML)
}

func (h *CommandHandler) handleStatus(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	settings, err := h.repo.GetChatSettings(msg.Chat.ID)
	if err != nil {
		return h.commandError(c, "读取本群配置失败", err)
	}
	ignoredCount, err := h.repo.CountIgnoredUsers(msg.Chat.ID)
	if err != nil {
		return h.commandError(c, "读取忽略名单人数失败", err)
	}
	return c.Reply(&telebot.InputRichMessage{HTML: formatStatus(settings, ignoredCount)})
}

func (h *CommandHandler) handleIgnore(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	target, err := parseIgnoreTarget(c.Args(), msg.ReplyTo)
	if err != nil {
		return replyUsage(c, err)
	}
	added, err := h.repo.AddIgnoredUser(msg.Chat.ID, target, msg.Sender.ID)
	if err != nil {
		return h.commandError(c, "更新忽略名单失败", err)
	}
	if !added {
		return c.Reply(fmt.Sprintf("用户 <code>%d</code> 已在忽略名单中。", target), telebot.ModeHTML)
	}
	return c.Reply(fmt.Sprintf("✅ <b>已加入忽略名单</b>\n不再检测用户 <code>%d</code> 发送的内容。", target), telebot.ModeHTML)
}

func (h *CommandHandler) handleUnignore(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	target, err := parseIgnoreTarget(c.Args(), msg.ReplyTo)
	if err != nil {
		return replyUsage(c, err)
	}
	removed, err := h.repo.RemoveIgnoredUser(msg.Chat.ID, target)
	if err != nil {
		return h.commandError(c, "移除忽略名单成员失败", err)
	}
	if !removed {
		return c.Reply(fmt.Sprintf("用户 <code>%d</code> 当前不在忽略名单中。", target), telebot.ModeHTML)
	}
	return c.Reply(fmt.Sprintf("✅ <b>已移出忽略名单</b>\n恢复检测用户 <code>%d</code> 发送的内容。", target), telebot.ModeHTML)
}

func (h *CommandHandler) handleIgnoreList(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	ignored, err := h.repo.ListIgnoredUsers(msg.Chat.ID)
	if err != nil {
		return h.commandError(c, "读取忽略名单失败", err)
	}
	return c.Reply(&telebot.InputRichMessage{HTML: formatIgnoreList(ignored), SkipEntityDetection: true})
}

func (h *CommandHandler) handleCooldown(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	seconds, err := parseCooldownSeconds(c.Args())
	if err != nil {
		return replyUsage(c, err)
	}
	if err := h.repo.SetChatCooldown(msg.Chat.ID, seconds, msg.Sender.ID); err != nil {
		return h.commandError(c, "设置提醒冷却间隔失败", err)
	}
	if seconds == 0 {
		return c.Reply("⏱ <b>已取消提醒冷却</b>，符合条件时立即提醒。", telebot.ModeHTML)
	}
	return c.Reply(fmt.Sprintf("⏱ 两次提醒至少间隔 <b>%d 秒</b>。", seconds), telebot.ModeHTML)
}

func (h *CommandHandler) handleMention(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	enabled, err := parseMentionOption(c.Args())
	if err != nil {
		return replyUsage(c, err)
	}
	if err := h.repo.SetChatMention(msg.Chat.ID, enabled, msg.Sender.ID); err != nil {
		return h.commandError(c, "设置提及提醒失败", err)
	}
	if enabled {
		return c.Reply("✅ <b>已开启提及</b>，提醒时会 @ 重复发送者。", telebot.ModeHTML)
	}
	return c.Reply("✅ <b>已关闭提及</b>，提醒时只显示成员姓名。", telebot.ModeHTML)
}

// authorize 校验群聊与管理员身份。失败时已回复用户，返回 ok=false。
func (h *CommandHandler) authorize(c telebot.Context) (*telebot.Message, bool) {
	msg := c.Message()
	if msg == nil || msg.Chat == nil {
		return nil, false
	}
	if msg.Chat.Type == telebot.ChatPrivate {
		_ = c.Reply("此命令仅支持在群聊中使用。")
		return nil, false
	}
	if msg.Sender == nil {
		_ = c.Reply("无法识别发送者身份，操作已取消。")
		return nil, false
	}

	ok, err := h.admins.IsAdmin(msg.Chat, msg.Sender)
	if err != nil {
		slog.Error("管理员校验失败",
			"trace_id", logger.TraceIDFromContext(c),
			"chat_id", msg.Chat.ID,
			"user_id", msg.Sender.ID,
			"error", err.Error(),
		)
		_ = c.Reply("无法验证管理员权限，请稍后重试。")
		return nil, false
	}
	if !ok {
		_ = c.Reply("权限不足，此命令仅限群主或管理员使用。")
		return nil, false
	}
	return msg, true
}

func (h *CommandHandler) commandError(c telebot.Context, action string, err error) error {
	slog.Error(action,
		"trace_id", logger.TraceIDFromContext(c),
		"error", err.Error(),
	)
	return c.Reply(action + "，请稍后重试。")
}

func formatStatus(settings *models.ChatSettings, ignoredCount int64) string {
	state := "已开启"
	if !settings.Enabled {
		state = "已关闭"
	}
	mention := "已开启"
	if !settings.MentionEnabled {
		mention = "已关闭"
	}
	cooldown := fmt.Sprintf("%d 秒", settings.CooldownSeconds)
	if settings.CooldownSeconds == 0 {
		cooldown = "0 秒（不限）"
	}
	return fmt.Sprintf(`<h3>⚙️ 本群配置</h3>
<p><mark>检测状态：%s</mark></p>
<p>提醒冷却：%s<br>提及发送者：%s<br>忽略名单：%d 人</p>`, state, cooldown, mention, ignoredCount)
}

func formatIgnoreList(ignored []models.ChatIgnoredUser) string {
	if len(ignored) == 0 {
		return "当前群聊忽略名单为空。"
	}

	shown := ignored[:min(len(ignored), ignoreListLimit)]
	var sb strings.Builder
	fmt.Fprintf(&sb, "<h3>🙈 本群忽略名单（共 %d 人）</h3>", len(ignored))
	if len(ignored) > len(shown) {
		fmt.Fprintf(&sb, "<p><i>仅展示前 %d 人。</i></p>", len(shown))
	}
	const compactLimit = 5
	if len(shown) > compactLimit {
		sb.WriteString("<details><summary>查看成员 ID</summary>")
	}
	sb.WriteString("<ol>")
	for _, item := range shown {
		fmt.Fprintf(&sb, "<li><code>%d</code></li>", item.UserID)
	}
	sb.WriteString("</ol>")
	if len(shown) > compactLimit {
		sb.WriteString("</details>")
	}
	return sb.String()
}
