package bot

import (
	"errors"
	"testing"
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/models"
)

func TestRankFollowsConfirmedReplies(t *testing.T) {
	p, r, _ := setupProcessor(t)
	if err := r.SetChatCooldown(testChatID, 30, 1); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 15, 59, 59, 0, time.UTC)
	p.now = func() time.Time { return now }
	p.cooldown.now = p.now
	message := func(id int, user int64) *telebot.Message {
		return textMessage(testChatID, user, "A", "this message is repeated many times", id)
	}
	first := message(10, 1)
	second := message(20, 2)
	confirmed := now.Add(2 * time.Second)
	attempts := 0
	send := func(string) error {
		return sendReplyWithRetry(func() error {
			attempts++
			if attempts == 1 {
				return telebot.FloodError{RetryAfter: 2}
			}
			return nil
		}, 3, func(wait time.Duration) { now = now.Add(wait) })
	}
	for _, msg := range []*telebot.Message{first, second, second, message(30, 3), message(40, 4)} {
		if err := p.ProcessMessage(msg, "trace", send); err != nil {
			t.Fatal(err)
		}
	}
	if attempts != 2 {
		t.Fatalf("got %d attempts, want one retry then no replay, silent or cooldown reply", attempts)
	}
	now = now.Add(time.Minute)
	failure := errors.New("send failed")
	if err := p.ProcessMessage(message(50, 5), "trace", func(string) error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("got %v, want send failure", err)
	}

	stats, err := r.GetTopRescuers(testChatID, time.Time{}, 10)
	if err != nil || len(stats) != 1 || stats[0].UserID != 2 || stats[0].RescueCount != 1 {
		t.Fatalf("ranking = %+v, %v, want one successful reply for sender 2", stats, err)
	}
	count, err := r.CountUserAlerts(testChatID, 2, confirmed)
	if err != nil || count != 1 {
		t.Fatalf("count at confirmation boundary = %d, %v", count, err)
	}
	last, ok, err := r.LastUserAlert(testChatID, 2)
	if err != nil || !ok || !last.Equal(confirmed) {
		t.Fatalf("last alert = %v, %v, %v, want %v", last, ok, err, confirmed)
	}
}

func TestAlertWriteFailureDoesNotResendOrReleasePair(t *testing.T) {
	p, r, db := setupProcessor(t)
	if err := db.Exec(`CREATE TRIGGER reject_confirmation BEFORE UPDATE OF alerted_at ON forward_logs
		BEGIN SELECT RAISE(ABORT, 'test failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	rec := &replyRecorder{}
	msg := textMessage(testChatID, 1, "A", "this message is repeated many times", 10)
	if err := p.ProcessMessage(msg, "trace", rec.reply); err != nil {
		t.Fatal(err)
	}
	msg.ID = 20
	msg.AlbumID = "a"
	if err := p.ProcessMessage(msg, "trace", rec.reply); err == nil {
		t.Fatal("expected confirmation error")
	}
	var record models.ForwardRecord
	if err := db.First(&record).Error; err != nil {
		t.Fatal(err)
	}
	if record.PendingPair == nil || *record.PendingPair || !p.albums.Seen(testChatID, msg.AlbumID) {
		t.Fatal("delivered reply lost its pair or album suppression")
	}
	if err := p.ProcessMessage(msg, "trace", rec.reply); err != nil {
		t.Fatal(err)
	}
	if len(rec.messages) != 1 {
		t.Fatalf("sent %d replies, want exactly one", len(rec.messages))
	}
	if stats, err := r.GetTopRescuers(testChatID, time.Time{}, 10); err != nil || len(stats) != 0 {
		t.Fatalf("missing confirmation must not be inferred from pair state: %+v, %v", stats, err)
	}
}
