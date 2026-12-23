package resilience

import (
	"container/list"
	"sync"

	"golang.org/x/time/rate"
)

// clientBuckets keeps at most maxClients limiters and drops the least recently
// used one to admit a new client, so a flood of addresses cannot grow memory.
type clientBuckets struct {
	mu         sync.Mutex
	maxClients int
	order      *list.List // front is the most recently used
	byKey      map[string]*list.Element
}

type clientBucket struct {
	key     string
	limiter *rate.Limiter
}

func newClientBuckets(maxClients int) *clientBuckets {
	return &clientBuckets{maxClients: maxClients, order: list.New(), byKey: make(map[string]*list.Element)}
}

// get returns the limiter of key, creating it with newLimiter when absent.
func (b *clientBuckets) get(key string, newLimiter func() *rate.Limiter) *rate.Limiter {
	b.mu.Lock()
	defer b.mu.Unlock()
	if element, ok := b.byKey[key]; ok {
		b.order.MoveToFront(element)
		return element.Value.(*clientBucket).limiter
	}
	if b.order.Len() >= b.maxClients {
		b.remove(b.order.Back())
	}
	bucket := &clientBucket{key: key, limiter: newLimiter()}
	b.byKey[key] = b.order.PushFront(bucket)
	return bucket.limiter
}

// dropIdle removes every limiter back at full burst: its client has been idle long enough to lose nothing.
func (b *clientBuckets) dropIdle() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for element := b.order.Back(); element != nil; {
		previous := element.Prev()
		limiter := element.Value.(*clientBucket).limiter
		if limiter.Tokens() >= float64(limiter.Burst()) {
			b.remove(element)
		}
		element = previous
	}
}

func (b *clientBuckets) len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.order.Len()
}

func (b *clientBuckets) remove(element *list.Element) {
	delete(b.byKey, element.Value.(*clientBucket).key)
	b.order.Remove(element)
}
