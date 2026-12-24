package repo

import (
	"testing"
	"time"

	"mars-rescue-bot/internal/models"
	"mars-rescue-bot/internal/policy"
)

func TestDeliveryResultIsExclusiveAndAtomic(t *testing.T) {
	r := setupRepo(t)
	record, _, err := r.FindOrCreateRecord(-100, "k", 10, 1, 1000)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := r.DecideAndLog(record, 20, 2, 5, time.Minute, 1100, time.Now())
	if err != nil || claim.Decision != policy.ReadyToSend {
		t.Fatalf("claim %+v: %v", claim, err)
	}
	finish := func(decision policy.Decision) error {
		return r.FinishDelivery(record, 20, claim.Seq, decision, time.Now())
	}
	if err := r.db.Exec(`CREATE TRIGGER reject_release BEFORE UPDATE OF pending_pair ON forward_records
		BEGIN SELECT RAISE(ABORT, 'test failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if err := finish(policy.CooldownSuppressed); err == nil {
		t.Fatal("expected failed transaction")
	}
	logs, err := r.ListRecordLogs(record.ID)
	if err != nil || len(logs) != 2 || logs[1].SilentReason != nil || logs[1].AlertedAt != nil {
		t.Fatalf("partial write: %+v, %v", logs, err)
	}
	if err := r.db.Exec("DROP TRIGGER reject_release").Error; err != nil {
		t.Fatal(err)
	}
	if err := finish(policy.CooldownSuppressed); err != nil {
		t.Fatal(err)
	}
	if err := finish(policy.Alerted); err == nil {
		t.Fatal("overwrote suppression with success")
	}
	var stored models.ForwardRecord
	if err := r.db.First(&stored, record.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.PendingPair == nil || !*stored.PendingPair {
		t.Fatal("cooldown failed to release pair")
	}

	next, err := r.DecideAndLog(record, 30, 3, 5, time.Minute, 1200, time.Now())
	if err != nil || next.Decision != policy.ReadyToSend {
		t.Fatalf("next %+v: %v", next, err)
	}
	if err := r.FinishDelivery(record, 30, next.Seq, policy.Alerted, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := r.FinishDelivery(record, 30, next.Seq, policy.SendFailed, time.Now()); err == nil {
		t.Fatal("overwrote success with failure")
	}
	stats, err := r.GetTopRescuers(-100, time.Time{}, 10)
	if err != nil || len(stats) != 1 || stats[0].UserID != 3 || stats[0].RescueCount != 1 {
		t.Fatalf("ranking %+v: %v", stats, err)
	}
}

func TestDelayedFailureCannotUndoLaterPair(t *testing.T) {
	r := setupRepo(t)
	record, _, err := r.FindOrCreateRecord(-100, "k", 10, 1, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{20, 30, 40} {
		if _, err := r.DecideAndLog(record, id, 1, 5, time.Minute, 1000, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.FinishDelivery(record, 20, 2, policy.SendFailed, time.Now()); err != nil {
		t.Fatal(err)
	}
	var stored models.ForwardRecord
	if err := r.db.First(&stored, record.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.PendingPair == nil || *stored.PendingPair || stored.ForwardCount != 4 {
		t.Fatalf("newer claim changed: %+v", stored)
	}
	logs, err := r.ListRecordLogs(record.ID)
	if err != nil || len(logs) != 4 || logs[1].SilentReason == nil || *logs[1].SilentReason != policy.SendFailed || logs[3].SilentReason != nil {
		t.Fatalf("wrong result: %+v, %v", logs, err)
	}
}
