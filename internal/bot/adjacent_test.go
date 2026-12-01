package bot

import (
	"testing"
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/models"
)

func processAdjacentText(t *testing.T, p *Processor, rec *replyRecorder, text string, msgID int, userID int64) {
	t.Helper()
	if err := p.ProcessMessage(textMessage(testChatID, userID, "A", text, msgID), "trace", rec.reply); err != nil {
		t.Fatalf("ProcessMessage(msg %d) error = %v", msgID, err)
	}
}

func TestAdjacentRepeatGapBoundary(t *testing.T) {
	t.Run("gap 5 is exempt", func(t *testing.T) {
		p, _, db := setupProcessor(t)
		p.adjacentRepeatGap = AdjacentRepeatGap
		rec := &replyRecorder{}

		processAdjacentText(t, p, rec, "adjacent text still counts now", 10, 1)
		processAdjacentText(t, p, rec, "adjacent text still counts now", 15, 2)

		if len(rec.messages) != 0 {
			t.Errorf("replies = %#v, want none for gap 5", rec.messages)
		}
		var record models.ForwardRecord
		if err := db.First(&record).Error; err != nil {
			t.Fatalf("load record: %v", err)
		}
		if record.ForwardCount != 2 {
			t.Errorf("ForwardCount = %d, want 2", record.ForwardCount)
		}
		if record.LastOccurrenceMsgID == nil || *record.LastOccurrenceMsgID != 15 {
			t.Errorf("LastOccurrenceMsgID = %v, want 15", record.LastOccurrenceMsgID)
		}
		if record.PendingPair == nil || !*record.PendingPair {
			t.Errorf("PendingPair = %v, want true (adjacent repeat must not flip pairing)", record.PendingPair)
		}
	})

	t.Run("gap 6 is normal pairing", func(t *testing.T) {
		p, _, db := setupProcessor(t)
		p.adjacentRepeatGap = AdjacentRepeatGap
		rec := &replyRecorder{}

		processAdjacentText(t, p, rec, "adjacent text still counts now", 10, 1)
		processAdjacentText(t, p, rec, "adjacent text still counts now", 16, 2)

		if len(rec.messages) != 1 {
			t.Fatalf("replies = %#v, want 1 for gap 6", rec.messages)
		}
		var record models.ForwardRecord
		if err := db.First(&record).Error; err != nil {
			t.Fatalf("load record: %v", err)
		}
		if record.ForwardCount != 2 {
			t.Errorf("ForwardCount = %d, want 2", record.ForwardCount)
		}
		if record.LastOccurrenceMsgID == nil || *record.LastOccurrenceMsgID != 16 {
			t.Errorf("LastOccurrenceMsgID = %v, want 16", record.LastOccurrenceMsgID)
		}
		if record.PendingPair == nil || *record.PendingPair {
			t.Errorf("PendingPair = %v, want false after alert", record.PendingPair)
		}
	})
}

func TestAdjacentRepeatLegacyNullLastMessageIDIsNotExempt(t *testing.T) {
	p, _, db := setupProcessor(t)
	p.adjacentRepeatGap = AdjacentRepeatGap
	rec := &replyRecorder{}

	key := textKeyFor(p.dedupSecret, "legacy adjacent message content here")
	legacy := models.ForwardRecord{
		ChatID:           testChatID,
		ContentKey:       key,
		FirstTargetMsgID: 10,
		FirstSenderID:    1,
		ForwardCount:     1,
	}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatalf("create legacy record: %v", err)
	}
	processAdjacentText(t, p, rec, "legacy adjacent message content here", 11, 2)

	if len(rec.messages) != 1 {
		t.Fatalf("replies = %#v, want 1 (NULL last_message_id is not exempt)", rec.messages)
	}
	var record models.ForwardRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatalf("load record: %v", err)
	}
	if record.LastOccurrenceMsgID == nil || *record.LastOccurrenceMsgID != 11 {
		t.Errorf("LastOccurrenceMsgID = %v, want 11 after normal occurrence", record.LastOccurrenceMsgID)
	}
	if record.PendingPair == nil || *record.PendingPair {
		t.Errorf("PendingPair = %v, want false after legacy parity alert", record.PendingPair)
	}
}

func TestAdjacentRepeatChainCountsForLeaderboardWithoutAlerts(t *testing.T) {
	p, r, db := setupProcessor(t)
	p.adjacentRepeatGap = AdjacentRepeatGap
	rec := &replyRecorder{}

	for i := 0; i < 10; i++ {
		processAdjacentText(t, p, rec, "chain text go on and on", 10+i, 1)
	}

	if len(rec.messages) != 0 {
		t.Errorf("replies = %#v, want none for a 10-message chain", rec.messages)
	}
	var record models.ForwardRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatalf("load record: %v", err)
	}
	if record.ForwardCount != 10 {
		t.Errorf("ForwardCount = %d, want 10", record.ForwardCount)
	}
	if record.LastOccurrenceMsgID == nil || *record.LastOccurrenceMsgID != 19 {
		t.Errorf("LastOccurrenceMsgID = %v, want 19", record.LastOccurrenceMsgID)
	}
	if record.PendingPair == nil || !*record.PendingPair {
		t.Errorf("PendingPair = %v, want true", record.PendingPair)
	}

	stats, err := r.GetTopRescuers(testChatID, time.Time{}, 10)
	if err != nil {
		t.Fatalf("GetTopRescuers() error = %v", err)
	}
	// 10 次出现里第 1 次是首次记录，排行榜只计后续 9 次重复出现。
	if len(stats) != 1 || stats[0].UserID != 1 || stats[0].RescueCount != 9 {
		t.Errorf("leaderboard = %#v, want user 1 with 9 repeat occurrences", stats)
	}
}

func TestAdjacentRepeatChainDoesNotFlipPairing(t *testing.T) {
	p, _, db := setupProcessor(t)
	p.adjacentRepeatGap = AdjacentRepeatGap
	rec := &replyRecorder{}

	for i := 0; i < 10; i++ {
		processAdjacentText(t, p, rec, "chain parity content stays here", 10+i, 1)
	}
	processAdjacentText(t, p, rec, "chain parity content stays here", 100, 2)
	processAdjacentText(t, p, rec, "chain parity content stays here", 200, 2)
	processAdjacentText(t, p, rec, "chain parity content stays here", 300, 2)

	if len(rec.messages) != 2 {
		t.Fatalf("replies = %#v, want alerts after the chain at msg 100 and 300", rec.messages)
	}
	var record models.ForwardRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatalf("load record: %v", err)
	}
	if record.ForwardCount != 13 {
		t.Errorf("ForwardCount = %d, want 13", record.ForwardCount)
	}
	if record.LastOccurrenceMsgID == nil || *record.LastOccurrenceMsgID != 300 {
		t.Errorf("LastOccurrenceMsgID = %v, want 300", record.LastOccurrenceMsgID)
	}
	if record.PendingPair == nil || *record.PendingPair {
		t.Errorf("PendingPair = %v, want false after the second post-chain alert", record.PendingPair)
	}
}

func TestAdjacentRepeatTimeWindowBoundary(t *testing.T) {
	t.Run("within 3 minutes is exempt", func(t *testing.T) {
		p, _, _ := setupProcessor(t)
		p.adjacentRepeatGap = AdjacentRepeatGap
		rec := &replyRecorder{}

		m1 := textMessage(testChatID, 1, "A", "adjacent window content stays here", 10)
		m1.Unixtime = 1_700_000_000
		m2 := textMessage(testChatID, 2, "B", "adjacent window content stays here", 13)
		m2.Unixtime = 1_700_000_120 // +2 minutes
		if err := p.ProcessMessage(m1, "trace", rec.reply); err != nil {
			t.Fatalf("m1 error = %v", err)
		}
		if err := p.ProcessMessage(m2, "trace", rec.reply); err != nil {
			t.Fatalf("m2 error = %v", err)
		}
		if len(rec.messages) != 0 {
			t.Errorf("replies = %#v, want none within 3 minutes", rec.messages)
		}
	})

	t.Run("over 3 minutes alerts even with small msg id gap", func(t *testing.T) {
		p, _, _ := setupProcessor(t)
		p.adjacentRepeatGap = AdjacentRepeatGap
		rec := &replyRecorder{}

		m1 := textMessage(testChatID, 1, "A", "adjacent window expired content here", 10)
		m1.Unixtime = 1_700_000_000
		m2 := textMessage(testChatID, 2, "B", "adjacent window expired content here", 13)
		m2.Unixtime = 1_700_000_240 // +4 minutes
		if err := p.ProcessMessage(m1, "trace", rec.reply); err != nil {
			t.Fatalf("m1 error = %v", err)
		}
		if err := p.ProcessMessage(m2, "trace", rec.reply); err != nil {
			t.Fatalf("m2 error = %v", err)
		}
		if len(rec.messages) != 1 {
			t.Fatalf("replies = %#v, want 1 when over 3 minutes", rec.messages)
		}
	})
}

func TestProcessorReplayIdempotencyAndNoUserStatsWrite(t *testing.T) {
	p, _, db := setupProcessor(t)
	buf := captureDecisionLog(t, p)
	rec := &replyRecorder{}

	first := textMessage(testChatID, 1, "A", "replayed payload should be idempotent", 10)
	if err := p.ProcessMessage(first, "trace", rec.reply); err != nil {
		t.Fatalf("first error = %v", err)
	}
	// 同 msg_id 重放首次消息：不提醒、不增计数、不写第二条流水。
	if err := p.ProcessMessage(first, "trace", rec.reply); err != nil {
		t.Fatalf("replay first error = %v", err)
	}

	// 相隔足够远的第二次出现应正常触发提醒，证明首条重放没有消耗配对位。
	second := textMessage(testChatID, 2, "B", "replayed payload should be idempotent", 20)
	if err := p.ProcessMessage(second, "trace", rec.reply); err != nil {
		t.Fatalf("second error = %v", err)
	}
	// 同 msg_id 重放第二次消息：幂等跳过，不再多发提醒也不多计次。
	if err := p.ProcessMessage(second, "trace", rec.reply); err != nil {
		t.Fatalf("replay second error = %v", err)
	}

	if len(rec.messages) != 1 {
		t.Fatalf("replies = %d (%#v), want 1", len(rec.messages), rec.messages)
	}

	var record models.ForwardRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatalf("load record: %v", err)
	}
	if record.ForwardCount != 2 {
		t.Errorf("ForwardCount = %d, want 2", record.ForwardCount)
	}
	if record.PendingPair == nil || *record.PendingPair {
		t.Errorf("PendingPair = %v, want false", record.PendingPair)
	}
	var logCount, userStatsCount int64
	db.Model(&models.ForwardLog{}).Count(&logCount)
	db.Model(&models.UserStats{}).Count(&userStatsCount)
	if logCount != 2 {
		t.Errorf("ForwardLog count = %d, want 2", logCount)
	}
	if userStatsCount != 0 {
		t.Errorf("UserStats count = %d, want 0 (unused table must not be written)", userStatsCount)
	}

	lines := readDecisions(t, buf)
	if len(lines) != 4 {
		t.Fatalf("decision lines = %d, want 4", len(lines))
	}
	wantDecisions := []string{
		DecisionPairedSilent,
		DecisionDuplicateDelivery,
		DecisionAlerted,
		DecisionDuplicateDelivery,
	}
	for i, want := range wantDecisions {
		if lines[i].Decision != want {
			t.Errorf("line[%d].Decision = %q, want %q", i, lines[i].Decision, want)
		}
	}
}

func TestProcessorOutOfOrderAdjacentArrival(t *testing.T) {
	p, _, db := setupProcessor(t)
	p.adjacentRepeatGap = AdjacentRepeatGap
	buf := captureDecisionLog(t, p)
	rec := &replyRecorder{}

	m10 := textMessage(testChatID, 1, "A", "concurrent out of order message text", 10)
	m10.Unixtime = 1_700_000_000
	m12 := textMessage(testChatID, 1, "A", "concurrent out of order message text", 12)
	m12.Unixtime = 1_700_000_002
	m11 := textMessage(testChatID, 1, "A", "concurrent out of order message text", 11)
	m11.Unixtime = 1_700_000_001

	for _, m := range []*telebot.Message{m10, m12, m11} {
		if err := p.ProcessMessage(m, "trace", rec.reply); err != nil {
			t.Fatalf("ProcessMessage(msg %d) error = %v", m.ID, err)
		}
	}

	if len(rec.messages) != 0 {
		t.Errorf("replies = %#v, want none for out-of-order adjacent spam", rec.messages)
	}
	var record models.ForwardRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatalf("load record: %v", err)
	}
	if record.ForwardCount != 3 {
		t.Errorf("ForwardCount = %d, want 3", record.ForwardCount)
	}
	if record.LastOccurrenceMsgID == nil || *record.LastOccurrenceMsgID != 12 {
		t.Errorf("LastOccurrenceMsgID = %v, want monotonic 12", record.LastOccurrenceMsgID)
	}
	if record.PendingPair == nil || !*record.PendingPair {
		t.Errorf("PendingPair = %v, want true", record.PendingPair)
	}

	lines := readDecisions(t, buf)
	if len(lines) != 3 || lines[2].Decision != DecisionAdjacentRepeatExempt {
		t.Errorf("decisions = %#v, want last decision %q", lines, DecisionAdjacentRepeatExempt)
	}
}

func TestIsAdjacentRepeatDeltaAndWindow(t *testing.T) {
	u := func(v int64) *int64 { return &v }
	now := time.Unix(1_700_000_000, 0)

	tests := []struct {
		name      string
		prevID    int
		currID    int
		prevUnix  *int64
		currUnix  *int64
		wantMatch bool
	}{
		{"same msg id is not adjacent", 10, 10, u(100), u(100), false},
		{"negative gap within window", 12, 11, u(102), u(101), true},
		{"negative gap outside window", 12, 11, u(400), u(100), false},
		{"negative gap over max gap", 20, 10, u(102), u(101), false},
		{"positive gap within window", 10, 15, u(100), u(200), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsAdjacentRepeat(tc.prevID, tc.currID, tc.prevUnix, tc.currUnix, now, now); got != tc.wantMatch {
				t.Errorf("IsAdjacentRepeat(%d, %d) = %v, want %v", tc.prevID, tc.currID, got, tc.wantMatch)
			}
		})
	}
}
