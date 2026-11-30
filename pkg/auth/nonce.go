package auth

import (
	"sync"
	"sync/atomic"
	"time"
)

const defaultNonceMax = 100_000

// NonceStore 进程内 nonce 去重，防简单重放；请求路径不扫全表。
type NonceStore struct {
	ttl    time.Duration
	max    int
	items  sync.Map // key -> expireUnix
	approx atomic.Int64
}

func NewNonceStore(ttl time.Duration, maxEntries int) *NonceStore {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if maxEntries <= 0 {
		maxEntries = defaultNonceMax
	}
	s := &NonceStore{ttl: ttl, max: maxEntries}
	go s.gcLoop()
	return s
}

// See 若 nonce 未见过则记录并返回 true；重复或容量满返回 false。
func (s *NonceStore) See(accessKey, nonce string, now time.Time) bool {
	if s == nil {
		return true
	}
	if now.IsZero() {
		now = time.Now()
	}
	key := accessKey + ":" + nonce
	expire := now.Add(s.ttl).Unix()
	if v, ok := s.items.Load(key); ok {
		if exp, _ := v.(int64); exp > now.Unix() {
			return false // replay
		}
	}
	if int(s.approx.Load()) >= s.max {
		return false
	}
	if _, loaded := s.items.LoadOrStore(key, expire); loaded {
		return false
	}
	s.approx.Add(1)
	return true
}

func (s *NonceStore) gcLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now().Unix()
		var n int64
		s.items.Range(func(k, v any) bool {
			exp, _ := v.(int64)
			if exp <= now {
				s.items.Delete(k)
			} else {
				n++
			}
			return true
		})
		s.approx.Store(n)
	}
}
