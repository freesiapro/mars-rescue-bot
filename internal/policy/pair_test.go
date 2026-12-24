package policy

import (
	"testing"
	"time"
)

func TestNextPair(t *testing.T) {
	waiting, consumed := true, false
	for _, tc := range []struct {
		name     string
		pending  *bool
		count    int
		adjacent bool
		want     PairStep
	}{
		{"adjacent keeps waiting", &waiting, 2, true, PairStep{AdjacentRepeatExempt, true}},
		{"adjacent keeps consumed", &consumed, 3, true, PairStep{AdjacentRepeatExempt, false}},
		{"waiting takes priority over parity", &waiting, 2, false, PairStep{ReadyToSend, false}},
		{"consumed takes priority over parity", &consumed, 3, false, PairStep{PairedSilent, true}},
		{"legacy odd", nil, 3, false, PairStep{ReadyToSend, false}},
		{"legacy even", nil, 4, false, PairStep{PairedSilent, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NextPair(tc.pending, tc.count, tc.adjacent); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAdjacencyBoundaries(t *testing.T) {
	rule := Adjacency{Gap: 5, Window: 3 * time.Minute}
	before, at, after := int64(100), int64(280), int64(281)
	now := time.Now()
	if !rule.Near(15, 10) || rule.Near(10, 16) || rule.Near(10, 10) {
		t.Fatal("unexpected message ID boundary")
	}
	if !rule.Within(&at, &before, now, now.Add(time.Hour)) || rule.Within(&before, &after, now, now) {
		t.Fatal("Telegram dates must take priority")
	}
	if rule.Within(nil, &before, now, now.Add(181*time.Second)) || !rule.Within(nil, nil, now, time.Time{}) {
		t.Fatal("unexpected legacy fallback")
	}
}
