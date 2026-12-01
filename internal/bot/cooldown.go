package bot

import (
	"sync"
	"time"
)

// Cooldown 是进程内的群级回复冷却器。
// 当前项目是单实例 SQLite 部署，内存实现足够，且避免每次提醒都写数据库。
type Cooldown struct {
	mu   sync.Mutex
	last map[int64]time.Time
	now  func() time.Time
}

func NewCooldown() *Cooldown {
	return &Cooldown{
		last: make(map[int64]time.Time),
		now:  time.Now,
	}
}

// Allow 报告本次回复是否允许，并在允许时记录本次回复时间。
// cooldown 为 0 时每条消息都允许。
func (c *Cooldown) Allow(chatID int64, cooldown time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if cooldown > 0 {
		if last, ok := c.last[chatID]; ok && now.Sub(last) < cooldown {
			return false
		}
	}
	c.last[chatID] = now
	return true
}

const defaultAlbumTTL = 2 * time.Minute

type albumKey struct {
	chatID  int64
	albumID string
}

// AlbumTracker 在进程内记录近期已发过一次提醒的相册（media_group_id），
// 防止转发多图相册时在短时间内连续触发多条提醒刷屏。
type AlbumTracker struct {
	mu   sync.Mutex
	seen map[albumKey]time.Time
	ttl  time.Duration
	now  func() time.Time
}

func NewAlbumTracker() *AlbumTracker {
	return &AlbumTracker{
		seen: make(map[albumKey]time.Time),
		ttl:  defaultAlbumTTL,
		now:  time.Now,
	}
}

// Seen 报告 (chatID, albumID) 是否在 ttl 内已经发出过提醒，同时惰性清理过期条目。
func (a *AlbumTracker) Seen(chatID int64, albumID string) bool {
	if a == nil || albumID == "" {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	now := a.now()
	a.cleanupLocked(now)
	exp, ok := a.seen[albumKey{chatID: chatID, albumID: albumID}]
	return ok && now.Before(exp)
}

// Mark 标记 (chatID, albumID) 已发出提醒。
func (a *AlbumTracker) Mark(chatID int64, albumID string) {
	if a == nil || albumID == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	now := a.now()
	a.cleanupLocked(now)
	a.seen[albumKey{chatID: chatID, albumID: albumID}] = now.Add(a.ttl)
}

func (a *AlbumTracker) cleanupLocked(now time.Time) {
	for k, exp := range a.seen {
		if !now.Before(exp) {
			delete(a.seen, k)
		}
	}
}
