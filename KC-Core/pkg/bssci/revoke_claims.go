package bssci

import "sync"

// revokeClaims keeps one decision about a queue id's dlDataRev on a session
// at a time: a queue id is held from the in-flight check until the send
// returned, and while an answer to a relocation is settled, after which the
// tracked operation keeps it in flight until the station answers. The zero
// value is ready to use.
type revokeClaims struct {
	mu      sync.Mutex
	freed   *sync.Cond
	claimed map[int64]struct{}
}

// claim reports whether queID was free and is now claimed by the caller.
func (c *revokeClaims) claim(queID int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, taken := c.claimed[queID]; taken {
		return false
	}
	c.take(queID)
	return true
}

// acquire waits until queID is free and claims it for the caller.
func (c *revokeClaims) acquire(queID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		if _, taken := c.claimed[queID]; !taken {
			break
		}
		if c.freed == nil {
			c.freed = sync.NewCond(&c.mu)
		}
		c.freed.Wait()
	}
	c.take(queID)
}

// take records queID as claimed; the caller holds mu.
func (c *revokeClaims) take(queID int64) {
	if c.claimed == nil {
		c.claimed = make(map[int64]struct{})
	}
	c.claimed[queID] = struct{}{}
}

// release frees queID for the next claim.
func (c *revokeClaims) release(queID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.claimed, queID)
	if c.freed != nil {
		c.freed.Broadcast()
	}
}
