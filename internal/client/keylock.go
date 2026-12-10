package client

import "sync"

// WithKeyLock runs fn while holding a per-key lock, serializing writes that the
// API loses when they run concurrently (e.g. assignments on one user attribute).
func (c *Client) WithKeyLock(key string, fn func() error) error {
	c.writeMu.Lock()
	if c.writeLocks == nil {
		c.writeLocks = make(map[string]*sync.Mutex)
	}
	l, ok := c.writeLocks[key]
	if !ok {
		l = &sync.Mutex{}
		c.writeLocks[key] = l
	}
	c.writeMu.Unlock()

	l.Lock()
	defer l.Unlock()
	return fn()
}
