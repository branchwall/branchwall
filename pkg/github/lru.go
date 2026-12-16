package github

// lru is a map bounded to max entries that, when full, evicts the entry
// used least recently: one at a time, never the whole map. A Get counts as
// a use. Not safe for concurrent use; the memo holds its own lock.
//
// The recency list is intrusive (each entry links to its neighbours) with
// a sentinel, so a hit is a map lookup and four pointer writes, and an add
// allocates one entry.
type lru[K comparable, V any] struct {
	max   int
	items map[K]*lruEntry[K, V]
	root  lruEntry[K, V] // sentinel: root.next is the newest, root.prev the oldest
}

type lruEntry[K comparable, V any] struct {
	prev, next *lruEntry[K, V]
	key        K
	val        V
}

// newLRU makes an lru of at most n entries (at least 1).
func newLRU[K comparable, V any](n int) *lru[K, V] {
	l := &lru[K, V]{max: max(n, 1), items: map[K]*lruEntry[K, V]{}}
	l.root.prev, l.root.next = &l.root, &l.root
	return l
}

func (l *lru[K, V]) Len() int { return len(l.items) }

// Get returns the value for k and marks it as just used.
func (l *lru[K, V]) Get(k K) (V, bool) {
	e, ok := l.items[k]
	if !ok {
		var zero V
		return zero, false
	}
	l.toFront(e)
	return e.val, true
}

// Add sets k to v and marks it as just used, evicting the least recently
// used entry if the lru is full.
func (l *lru[K, V]) Add(k K, v V) {
	if e, ok := l.items[k]; ok {
		e.val = v
		l.toFront(e)
		return
	}
	var e *lruEntry[K, V]
	if len(l.items) >= l.max {
		// Reuse the oldest entry rather than allocate a new one.
		e = l.root.prev
		l.unlink(e)
		delete(l.items, e.key)
	} else {
		e = &lruEntry[K, V]{}
	}
	e.key, e.val = k, v
	l.items[k] = e
	l.pushFront(e)
}

func (l *lru[K, V]) unlink(e *lruEntry[K, V]) {
	e.prev.next, e.next.prev = e.next, e.prev
	e.prev, e.next = nil, nil
}

func (l *lru[K, V]) pushFront(e *lruEntry[K, V]) {
	e.prev, e.next = &l.root, l.root.next
	l.root.next.prev = e
	l.root.next = e
}

func (l *lru[K, V]) toFront(e *lruEntry[K, V]) {
	if l.root.next == e {
		return
	}
	l.unlink(e)
	l.pushFront(e)
}
