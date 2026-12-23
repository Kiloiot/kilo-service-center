package auth

import (
	"container/list"
	"context"
	"sync"
	"time"

	authsvc "github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/auth"
)

// MemoryLoginFailureStore keeps per-account attempt counters and known
// clients in process memory for installations without Redis. A restart
// forgets them.
type MemoryLoginFailureStore struct {
	mu        sync.Mutex
	byAccount map[string]*list.Element
	// byUse holds every account least recently used first; at capacity the
	// front account is forgotten.
	byUse    *list.List
	window   time.Duration
	knownFor time.Duration
	capacity int
	now      func() time.Time
}

type attemptCount struct {
	count int
	ends  time.Time
}

type accountAttempts struct {
	account string
	total   attemptCount
	clients map[string]attemptCount
	known   map[string]time.Time
}

var _ authsvc.LoginAttemptStore = (*MemoryLoginFailureStore)(nil)

// NewMemoryLoginFailureStore counts attempts for window, keeps a client that
// signed in known for knownFor, and keeps at most capacity accounts.
func NewMemoryLoginFailureStore(window, knownFor time.Duration, capacity int) *MemoryLoginFailureStore {
	return &MemoryLoginFailureStore{
		byAccount: make(map[string]*list.Element),
		byUse:     list.New(),
		window:    window,
		knownFor:  knownFor,
		capacity:  capacity,
		now:       time.Now,
	}
}

// ReserveAttempt counts one attempt of client on account unless a limit refuses it.
func (s *MemoryLoginFailureStore) ReserveAttempt(_ context.Context, account, client string, limits authsvc.LoginLimits) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	attempts := s.touch(account, now)
	byClient := attempts.clients[client]
	if byClient.count >= limits.PerClient {
		return false, nil
	}
	if _, known := attempts.known[client]; attempts.total.count >= limits.PerAccount && !known {
		return false, nil
	}
	attempts.clients[client] = s.counted(byClient, now)
	attempts.total = s.counted(attempts.total, now)
	return true, nil
}

// ReleaseAttempt uncounts one reserved attempt; the windows keep running.
func (s *MemoryLoginFailureStore) ReleaseAttempt(_ context.Context, account, client string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	attempts := s.touch(account, s.now())
	if byClient, ok := attempts.clients[client]; ok {
		attempts.clients[client] = uncounted(byClient)
	}
	attempts.total = uncounted(attempts.total)
	return nil
}

// RecordSuccess forgets client's attempts, uncounts the reserved one from the
// account and keeps client known for knownFor.
func (s *MemoryLoginFailureStore) RecordSuccess(_ context.Context, account, client string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	attempts := s.touch(account, now)
	delete(attempts.clients, client)
	attempts.total = uncounted(attempts.total)
	attempts.known[client] = now.Add(s.knownFor)
	return nil
}

// ResetAccount forgets every attempt and known client of account.
func (s *MemoryLoginFailureStore) ResetAccount(_ context.Context, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if element, ok := s.byAccount[account]; ok {
		s.byUse.Remove(element)
		delete(s.byAccount, account)
	}
	return nil
}

// touch returns account's attempts without the counts and known clients that
// ended, as the most recently used account.
func (s *MemoryLoginFailureStore) touch(account string, now time.Time) *accountAttempts {
	if element, ok := s.byAccount[account]; ok {
		s.byUse.MoveToBack(element)
		attempts := element.Value.(*accountAttempts)
		attempts.prune(now)
		return attempts
	}
	if s.byUse.Len() >= s.capacity {
		forgotten := s.byUse.Remove(s.byUse.Front()).(*accountAttempts)
		delete(s.byAccount, forgotten.account)
	}
	attempts := &accountAttempts{
		account: account,
		clients: make(map[string]attemptCount),
		known:   make(map[string]time.Time),
	}
	s.byAccount[account] = s.byUse.PushBack(attempts)
	return attempts
}

func (s *MemoryLoginFailureStore) counted(c attemptCount, now time.Time) attemptCount {
	if c.count == 0 && !c.ends.After(now) {
		c.ends = now.Add(s.window)
	}
	c.count++
	return c
}

func uncounted(c attemptCount) attemptCount {
	if c.count > 0 {
		c.count--
	}
	return c
}

func (a *accountAttempts) prune(now time.Time) {
	if !a.total.ends.After(now) {
		a.total = attemptCount{}
	}
	for client, byClient := range a.clients {
		if !byClient.ends.After(now) {
			delete(a.clients, client)
		}
	}
	for client, ends := range a.known {
		if !ends.After(now) {
			delete(a.known, client)
		}
	}
}

func (s *MemoryLoginFailureStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byUse.Len()
}
