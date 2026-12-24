package policy

// Only ReadyToSend can reach the delivery middleware.
type Decision string

const (
	ReadyToSend          = "ready_to_send"
	DuplicateDelivery    = "duplicate_delivery"
	PairedSilent         = "paired_silent"
	AdjacentRepeatExempt = "adjacent_repeat_exempt"
	AlbumAlertSuppressed = "album_alert_suppressed"
	CooldownSuppressed   = "cooldown_suppressed"
	SendFailed           = "send_failed_rolled_back"
	Alerted              = "alerted"
)

type PairStep struct {
	Decision Decision
	Pending  bool
}

func NextPair(pending *bool, count int, adjacent bool) PairStep {
	waiting := count%2 == 1 // Legacy rows have no explicit pairing state.
	if pending != nil {
		waiting = *pending
	}
	switch {
	case adjacent:
		return PairStep{Decision: AdjacentRepeatExempt, Pending: waiting}
	case waiting:
		return PairStep{Decision: ReadyToSend, Pending: false}
	default:
		return PairStep{Decision: PairedSilent, Pending: true}
	}
}
