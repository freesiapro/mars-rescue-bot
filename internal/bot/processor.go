package bot

import (
	"errors"
	"log/slog"
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/logger"
	"mars-rescue-bot/internal/names"
	"mars-rescue-bot/internal/policy"
	"mars-rescue-bot/internal/repo"
)

// AdjacentRepeatGap 是同一内容连续刷屏的 message_id 间隔阈值。
// AdjacentRepeatWindow 是同一内容连续刷屏的时间窗口阈值。
// 只有两次出现的消息 ID 相差不超过 AdjacentRepeatGap 且时间差不超过 AdjacentRepeatWindow 时，
// 才视为同一波连续重复：只计数，不提醒。
const (
	AdjacentRepeatGap    = policy.AdjacentGap
	AdjacentRepeatWindow = policy.AdjacentWindow
)

// Processor 处理群内重复内容检测与回复。
// 配对规则：同一 (群, 内容键) 的出现按顺序两两配对。第 1、3、5… 次只记录，
// 第 2、4、6… 次与上一次组成一对并发送火星提醒。
// 同一波连续刷屏（消息 ID 相差不超过 AdjacentRepeatGap）只计数，不提醒，
// 也不消耗配对位置。
type Processor struct {
	detect               detectionHandler
	deliver              detectionHandler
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
	p := &Processor{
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
	p.detect = withExemptions(p.recordOccurrence, checkSource, p.checkChat, p.checkContent)
	p.deliver = withExemptions(p.sendAlert, p.checkAlbum, p.checkCooldown)
	return p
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
	d := &detection{msg: msg, traceID: traceID, reply: reply}
	var decision policy.Decision
	defer func() { logDecision(p.logger, msg, d.content, decision) }()
	decision, err := p.detect(d)
	return err
}

func (p *Processor) recordOccurrence(d *detection) (policy.Decision, error) {
	msg := d.msg
	record, first, err := p.repo.FindOrCreateRecord(msg.Chat.ID, d.content.Key, msg.ID, msg.Sender.ID, messageUnix(msg))
	if err != nil {
		return DecisionProcessingError, err
	}
	if first {
		return DecisionPairedSilent, nil
	}
	pair, err := p.repo.DecideAndLog(record, msg.ID, msg.Sender.ID, p.adjacentRepeatGap, p.adjacentRepeatWindow, messageUnix(msg), p.currentTime())
	if err != nil {
		return DecisionProcessingError, err
	}
	if pair.Decision != policy.ReadyToSend {
		return pair.Decision, nil
	}

	d.event = &duplicateEvent{
		record: record, sender: msg.Sender,
		kind: d.content.Kind, mediaSubject: d.content.MediaSubject,
	}
	return p.deliverClaim(d, pair.Seq)
}

func (p *Processor) deliverClaim(d *detection, seq int64) (policy.Decision, error) {
	msg, record := d.msg, d.event.record
	decision, sendErr := p.deliver(d)
	if decision == policy.Alerted {
		p.albums.Mark(msg.Chat.ID, msg.AlbumID)
	}
	if err := p.repo.FinishDelivery(record, msg.ID, seq, decision, p.currentTime()); err != nil {
		slog.Error("record delivery result failed", "trace_id", d.traceID, "record_id", record.ID, "message_id", msg.ID, "decision", decision, "error", err)
		return decision, errors.Join(sendErr, err)
	}
	return decision, sendErr
}

func (p *Processor) sendAlert(d *detection) (policy.Decision, error) {
	text := p.formatDuplicate(d.msg.Chat, d.event, d.settings.MentionEnabled)
	if err := d.reply(text); err != nil {
		slog.Error("send reply failed", "trace_id", d.traceID, "chat_id", d.msg.Chat.ID, "error", err)
		return DecisionSendFailedRolledBack, err
	}
	return DecisionAlerted, nil
}
