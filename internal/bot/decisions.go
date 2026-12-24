package bot

import "mars-rescue-bot/internal/policy"

// 每条消息最终只产生一个 dedup decision 值。新增分支时必须同步更新 README。
const (
	DecisionAlerted              = policy.Alerted
	DecisionPairedSilent         = policy.PairedSilent
	DecisionAdjacentRepeatExempt = policy.AdjacentRepeatExempt
	DecisionDuplicateDelivery    = policy.DuplicateDelivery
	DecisionShortTextSkipped     = "short_text_skipped"
	DecisionRepeatedCharSkipped  = "repeated_char_skipped"
	DecisionMentionOnly          = "mention_only"
	// DecisionCitationSkipped 表示这条转发对上了本群已记录的某一次出现，
	// 或回复内容与被回复消息相同。不写入 forward_records / forward_logs，
	// 不提醒，也不计入排行榜。频道转发不会走到这里。
	DecisionCitationSkipped = "citation_skipped"
	DecisionBotIgnored      = "bot_ignored"
	// DecisionForwardFromBotIgnored 是保留值：当前没有“转发来源是 bot”这一独立分支。
	// 只有 msg.Sender.IsBot（发送者本身是 bot）会被忽略。人类转发 bot 内容时
	// 与其他用户转发一样，按原作者和时间判断，因此该值当前不可达。
	DecisionForwardFromBotIgnored = "forward_from_bot_ignored"
	DecisionIgnoredUser           = "ignored_user"
	DecisionDisabledChat          = "disabled_chat"
	DecisionCooldownSuppressed    = policy.CooldownSuppressed
	DecisionAlbumAlertSuppressed  = policy.AlbumAlertSuppressed
	DecisionSendFailedRolledBack  = policy.SendFailed
	DecisionNoContent             = "no_content"
	DecisionPrivateChat           = "private_chat"
	DecisionCommand               = "command"
	DecisionUnsupportedType       = "unsupported_type"
	DecisionNoMessage             = "no_message"
	DecisionNoChat                = "no_chat"
	DecisionNoSender              = "no_sender"
	DecisionProcessingError       = "processing_error"
)
