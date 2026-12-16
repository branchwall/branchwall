package server

import (
	"net/netip"
	"sync"
	"time"
)

// rateKey is the key of a client address in the per-address limits: the
// address itself, or for IPv6 its /64. One host usually has a whole /64
// to itself, so keying by the full address would let it take a new
// address, and a fresh bucket, for every request.
func rateKey(addr string) string {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return addr
	}
	a = a.Unmap()
	if a.Is6() {
		p, _ := a.WithZone("").Prefix(64)
		return p.String()
	}
	return a.String()
}

// limiter is a keyed token bucket.
type limiter struct {
	mu    sync.Mutex
	rate  float64 // tokens per second
	burst float64
	now   func() time.Time
	m     map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(rate, burst float64, now func() time.Time) *limiter {
	return &limiter{rate: rate, burst: burst, now: now, m: map[string]*bucket{}}
}

func (l *limiter) allow(key string) bool { return l.allowAt(key, l.now()) }

// allowAt is allow at the given time, for callers with their own clock.
func (l *limiter) allowAt(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.m[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
	}
	if el := now.Sub(b.last).Seconds(); el > 0 {
		b.tokens = min(l.burst, b.tokens+el*l.rate)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// blocked reports whether key has no token left, without taking one.
func (l *limiter) blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.m[key]
	if !ok {
		return false
	}
	tokens := b.tokens
	if el := l.now().Sub(b.last).Seconds(); el > 0 {
		tokens = min(l.burst, tokens+el*l.rate)
	}
	return tokens < 1
}

// prune forgets buckets that have refilled completely.
func (l *limiter) prune() { l.pruneAt(l.now()) }

func (l *limiter) pruneAt(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, b := range l.m {
		if b.tokens+now.Sub(b.last).Seconds()*l.rate >= l.burst {
			delete(l.m, k)
		}
	}
}
