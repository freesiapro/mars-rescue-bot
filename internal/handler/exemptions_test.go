package handler

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gopkg.in/telebot.v4"
	"mars-rescue-bot/internal/bot"
	"mars-rescue-bot/internal/models"
)

func TestLinkRepeatHistoryAndRankAgree(t *testing.T) {
	h, r, db := setupHYW(t)
	p := bot.NewProcessor(r, hywTestSecret, h.names, time.UTC)
	var sent int
	reply := func(string) error { sent++; return nil }
	var last *telebot.Message
	for i := range 23 {
		first := hywTextMessage(hywTestChatID, 7, fmt.Sprintf("https://example.org/news/%d", i), 10*i+1)
		first.Unixtime = 1_800_000_000 + int64(i)*60
		second := hywTextMessage(hywTestChatID, 7, first.Text, first.ID+2+i%3)
		second.Unixtime = first.Unixtime + 4 + int64(i%5)
		for _, m := range []*telebot.Message{first, second, second} {
			if err := p.ProcessMessage(m, "link", reply); err != nil {
				t.Fatal(err)
			}
		}
		last = second
	}
	var total, silent int64
	if err := db.Model(&models.ForwardLog{}).Count(&total).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.ForwardLog{}).Where("silent_reason = ?", bot.DecisionAdjacentRepeatExempt).Count(&silent).Error; err != nil {
		t.Fatal(err)
	}
	if sent != 0 || total != 46 || silent != 23 {
		t.Fatalf("sent=%d rows=%d adjacent=%d", sent, total, silent)
	}
	if stats, err := r.GetTopRescuers(hywTestChatID, time.Time{}, 10); err != nil || len(stats) != 0 {
		t.Fatalf("ranking %+v: %v", stats, err)
	}
	if count, err := r.CountUserAlerts(hywTestChatID, 7, time.Time{}); err != nil || count != 0 {
		t.Fatalf("personal count %d: %v", count, err)
	}
	if err := r.SetChatEnabled(hywTestChatID, false, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddIgnoredUser(hywTestChatID, 7, 1); err != nil {
		t.Fatal(err)
	}
	last.Text = "edited"
	ctx, _ := runHYW(t, h, hywTestChatID, last)
	if got := assertHYWReplyToTarget(t, ctx, last); !strings.Contains(got, "连续重复") || !strings.Contains(got, "累计出现：2 次") {
		t.Fatal(got)
	}
}

func TestDeliveryReasonsSurviveNewProcessorAndSettings(t *testing.T) {
	h, r, db := setupHYW(t)
	p := bot.NewProcessor(r, hywTestSecret, h.names, time.UTC)
	if err := r.SetChatCooldown(hywTestChatID, 3600, 1); err != nil {
		t.Fatal(err)
	}
	photo := func(id int, key, album string) *telebot.Message {
		m := hywPhotoMessage(hywTestChatID, 7, key, id)
		m.AlbumID = album
		return m
	}
	sent := 0
	reply := func(string) error { sent++; return nil }
	msgs := []*telebot.Message{
		photo(10, "a", "a1"), photo(11, "b", "a1"), photo(12, "c", "a1"),
		photo(20, "a", "a2"), photo(21, "b", "a2"), photo(22, "c", "a3"), photo(30, "a", "a4"),
	}
	for _, m := range msgs {
		if err := p.ProcessMessage(m, "media", reply); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.SetChatCooldown(hywTestChatID, 0, 1); err != nil {
		t.Fatal(err)
	}
	failed := photo(40, "c", "a5")
	fail := errors.New("send failed")
	if err := p.ProcessMessage(failed, "media", func(string) error { return fail }); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	p = bot.NewProcessor(r, hywTestSecret, h.names, time.UTC)
	if err := p.ProcessMessage(photo(50, "c", "a6"), "media", reply); err != nil {
		t.Fatal(err)
	}
	if err := p.ProcessMessage(photo(51, "b", "a6"), "media", reply); err != nil {
		t.Fatal(err)
	}
	before := tableCounts(t, db)
	for _, tc := range []struct {
		msg  *telebot.Message
		want string
	}{
		{msgs[3], "此次已发送提醒"},
		{msgs[4], "同一相册已提醒过"},
		{msgs[5], "群提醒冷却期"},
		{msgs[6], "新一轮配对"},
		{failed, "提醒发送失败"},
	} {
		ctx, _ := runHYW(t, h, hywTestChatID, tc.msg)
		if got := assertHYWReplyToTarget(t, ctx, tc.msg); !strings.Contains(got, tc.want) {
			t.Errorf("message %d = %s, want %s", tc.msg.ID, got, tc.want)
		}
	}
	if tableCounts(t, db) != before {
		t.Fatal("lookups changed rows")
	}
	stats, err := r.GetTopRescuers(hywTestChatID, time.Time{}, 10)
	if err != nil || len(stats) != 1 || stats[0].RescueCount != sent || sent != 2 {
		t.Fatalf("replies=%d ranking=%+v err=%v", sent, stats, err)
	}
	if count, err := r.CountUserAlerts(hywTestChatID, 7, time.Time{}); err != nil || count != int64(sent) {
		t.Fatalf("personal count %d: %v", count, err)
	}
}

func TestHistoricalLookupUsesRecordedDecisionBeforeProximity(t *testing.T) {
	h, r, _ := setupHYW(t)
	p := bot.NewProcessor(r, hywTestSecret, h.names, time.UTC)
	first := hywTextMessage(hywTestChatID, 1, "https://example.org/a", 10)
	second := hywTextMessage(hywTestChatID, 2, first.Text, 20)
	third := hywTextMessage(hywTestChatID, 3, first.Text, 13)
	fourth := hywTextMessage(hywTestChatID, 4, first.Text, 22)
	for _, m := range []*telebot.Message{first, second, third, fourth} {
		if err := p.ProcessMessage(m, "order", func(string) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	ctx, _ := runHYW(t, h, hywTestChatID, fourth)
	if got := assertHYWReplyToTarget(t, ctx, fourth); !strings.Contains(got, "连续重复") {
		t.Fatal(got)
	}
	logs := []models.ForwardLog{{TargetMsgID: 10}, {TargetMsgID: 20}, {TargetMsgID: 13}, {TargetMsgID: 22}}
	if got := deriveHYWDecision(&models.ForwardRecord{FirstTargetMsgID: 10}, logs, 22); !strings.Contains(got, "连续重复") {
		t.Fatal(got)
	}
}
