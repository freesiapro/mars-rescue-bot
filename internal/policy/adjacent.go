package policy

import "time"

const (
	AdjacentGap    = 5
	AdjacentWindow = 3 * time.Minute
)

type Adjacency struct {
	Gap    int
	Window time.Duration
}

// Near lets the writer avoid loading timestamps for unrelated messages.
func (a Adjacency) Near(previousID, currentID int) bool {
	gap := currentID - previousID
	if gap < 0 {
		gap = -gap
	}
	return gap > 0 && gap <= a.Gap
}

// Within prefers Telegram's timestamps and tolerates out-of-order delivery.
func (a Adjacency) Within(previousUnix, currentUnix *int64, previousAt, currentAt time.Time) bool {
	if a.Window <= 0 {
		return true
	}
	if previousUnix != nil && *previousUnix > 0 && currentUnix != nil && *currentUnix > 0 {
		previousAt = time.Unix(*previousUnix, 0)
		currentAt = time.Unix(*currentUnix, 0)
	}
	return previousAt.IsZero() || currentAt.IsZero() || currentAt.Sub(previousAt).Abs() <= a.Window
}
