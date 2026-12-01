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
	return c.Reply(
		"🚀 <b>火星救援指挥部已就绪</b>\n\n"+
			"本机器人驻守群聊，专司监测星际信号延迟。当群内再次出现相同内容时，机器人将及时发出「火星救援」提醒，并为各位成员记录火星档案（即重复发送次数）。\n\n"+
			"<b>检测规则</b>\n"+
			"• <b>适用范围</b>：文本（含富文本）、纯链接、图片、视频、文件及频道转发。\n"+
			"• <b>触发方式</b>：首次出现仅记录，不提醒，也不计入重复次数；同一内容通常每隔一次触发一次提醒（第 2、4、6… 次）。紧邻的连续重复仅计数，不提醒；冷却间隔内不重复提醒。\n"+
			"• <b>匹配与豁免</b>：文本忽略大小写、全半角及标点差异，过短文本、纯表情、单字符重复及仅含 @ 提及的消息不记录；GIF 动图、贴纸、音频与命令不参与检测；频道转发按原帖识别；再次转发本群已记录消息或回复并重复原消息内容时不记录，从其他会话转发的相同内容仍会检测。\n\n"+
			"<b>常用命令</b>\n"+
			"/hyw — 回复一条消息，查询其记录状态、累计出现次数（含首次）及本次提醒情况（只读）\n"+
			"/mars_rank — 查看本群火星驻留榜（重复发送排行），支持附加 <code>week</code>、<code>month</code> 或 <code>all</code>（默认本周）\n"+
			"/mars_me — 查看个人在本群的火星档案（重复发送统计）\n"+
			"/mars_privacy — 查看数据收集范围与保留策略\n"+
			"/changelog — 查看更新日志，支持附加正整数指定条数（默认 1 条，最多 10 条）\n\n"+
			"<b>管理员命令</b>\n"+
			"/mars_status — 查看本群当前配置\n"+
			"/mars_on — 开启本群重复检测\n"+
			"/mars_off — 关闭本群重复检测\n"+
			"/mars_cooldown — 设置提醒冷却间隔（0–86400 秒，0 表示不限）\n"+
			"/mars_mention — 设置提醒时是否提及发送者（<code>on</code> / <code>off</code>）\n"+
			"/mars_ignore — 将指定成员加入忽略名单（回复其消息或提供数字用户 ID）\n"+
			"/mars_unignore — 将指定成员移出忽略名单（回复其消息或提供数字用户 ID）\n"+
			"/mars_ignore_list — 查看本群忽略名单",
		telebot.ModeHTML,
	)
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
		return c.Reply(err.Error(), telebot.ModeHTML)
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
	return c.Reply(text, telebot.ModeHTML)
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

	return c.Reply(bot.FormatUserStats(weekCount, monthCount, totalCount, last, h.statsLoc), telebot.ModeHTML)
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
	return c.Reply("✅ 已关闭本群重复内容检测，火星救援雷达已休眠。关闭期间将不再记录消息或发送提醒；如需恢复，请发送 /mars_on。")
}

func (h *CommandHandler) handleOn(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	if err := h.repo.SetChatEnabled(msg.Chat.ID, true, msg.Sender.ID); err != nil {
		return h.commandError(c, "开启本群检测失败", err)
	}
	return c.Reply("✅ 已开启本群重复内容检测，火星救援雷达恢复值守。")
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
	return c.Reply(formatStatus(settings, ignoredCount), telebot.ModeHTML)
}

func (h *CommandHandler) handleIgnore(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	target, err := parseIgnoreTarget(c.Args(), msg.ReplyTo)
	if err != nil {
		return c.Reply(err.Error(), telebot.ModeHTML)
	}
	added, err := h.repo.AddIgnoredUser(msg.Chat.ID, target, msg.Sender.ID)
	if err != nil {
		return h.commandError(c, "更新忽略名单失败", err)
	}
	if !added {
		return c.Reply(fmt.Sprintf("用户 %d 已在忽略名单中，无需重复添加。", target))
	}
	return c.Reply(fmt.Sprintf("✅ 已将用户 %d 加入忽略名单，此后将不再检测其发送的内容。", target))
}

func (h *CommandHandler) handleUnignore(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	target, err := parseIgnoreTarget(c.Args(), msg.ReplyTo)
	if err != nil {
		return c.Reply(err.Error(), telebot.ModeHTML)
	}
	removed, err := h.repo.RemoveIgnoredUser(msg.Chat.ID, target)
	if err != nil {
		return h.commandError(c, "移除忽略名单成员失败", err)
	}
	if !removed {
		return c.Reply(fmt.Sprintf("用户 %d 当前不在忽略名单中。", target))
	}
	return c.Reply(fmt.Sprintf("✅ 已将用户 %d 移出忽略名单，此后将恢复对其内容的检测。", target))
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
	return c.Reply(formatIgnoreList(ignored), telebot.ModeHTML)
}

func (h *CommandHandler) handleCooldown(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	seconds, err := parseCooldownSeconds(c.Args())
	if err != nil {
		return c.Reply(err.Error(), telebot.ModeHTML)
	}
	if err := h.repo.SetChatCooldown(msg.Chat.ID, seconds, msg.Sender.ID); err != nil {
		return h.commandError(c, "设置提醒冷却间隔失败", err)
	}
	if seconds == 0 {
		return c.Reply("⏱ 已取消提醒冷却间隔，符合条件的重复内容将立即提醒。")
	}
	return c.Reply(fmt.Sprintf("⏱ 已将提醒冷却间隔设为 %d 秒。", seconds))
}

func (h *CommandHandler) handleMention(c telebot.Context) error {
	msg, ok := h.authorize(c)
	if !ok {
		return nil
	}
	enabled, err := parseMentionOption(c.Args())
	if err != nil {
		return c.Reply(err.Error(), telebot.ModeHTML)
	}
	if err := h.repo.SetChatMention(msg.Chat.ID, enabled, msg.Sender.ID); err != nil {
		return h.commandError(c, "设置提及提醒失败", err)
	}
	if enabled {
		return c.Reply("✅ 已开启提及功能，发送提醒时将 @ 重复发送者。")
	}
	return c.Reply("✅ 已关闭提及功能，发送提醒时将不再 @ 重复发送者。")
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
	var sb strings.Builder
	sb.WriteString("⚙️ <b>本群配置</b>\n\n")
	sb.WriteString(fmt.Sprintf("• 检测状态：%s\n", state))
	sb.WriteString(fmt.Sprintf("• 提醒冷却：%s\n", cooldown))
	sb.WriteString(fmt.Sprintf("• 提及发送者：%s\n", mention))
	sb.WriteString(fmt.Sprintf("• 忽略名单：%d 人", ignoredCount))
	return sb.String()
}

func formatIgnoreList(ignored []models.ChatIgnoredUser) string {
	if len(ignored) == 0 {
		return "当前群聊忽略名单为空。"
	}

	shown := ignored
	if len(shown) > ignoreListLimit {
		shown = shown[:ignoreListLimit]
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("🙈 <b>本群忽略名单</b>（共 %d 人）\n\n", len(ignored)))
	for i, item := range shown {
		sb.WriteString(fmt.Sprintf("%d. <code>%d</code>\n", i+1, item.UserID))
	}
	if len(ignored) > len(shown) {
		sb.WriteString(fmt.Sprintf("\n注：名单过长，当前仅展示前 %d 人。\n", ignoreListLimit))
	}
	return sb.String()
}
