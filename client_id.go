package hotline

import (
	"errors"
	"fmt"
	"math"
)

// ErrIDUsed is returned by [Client.Send] and [Client.Do] for an ID that may
// have been used before. Reusing an ID could misdirect a late reply.
var ErrIDUsed = errors.New("hotline: request ID was used before")

// ErrIDsExhausted means the client cannot allocate another request ID.
// Reconnect to start a new sequence.
var ErrIDsExhausted = errors.New("hotline: transaction IDs exhausted")

// NextID reserves an ID for a request that needs one before it is sent.
// The login uses ID 1. [Client.Send] and [Client.Do] assign an ID automatically
// to requests with ID 0.
//
// An explicit ID must be an unused reservation or greater than all IDs
// assigned so far. A higher ID advances the sequence. Other IDs result in
// [ErrIDUsed]. An unused reservation expires after [MaxPending] more calls
// to NextID.
//
// The sequence never wraps. After the last ID, NextID returns 0 and automatic
// assignment fails with [ErrIDsExhausted].
func (c *Client) NextID() uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	id, err := c.nextID()
	if err != nil {
		return 0
	}
	c.reserve(id)
	return id
}

// reserve records that NextID gave out id, forgetting the oldest such ID if MaxPending are
// recorded. c.mu must be held.
func (c *Client) reserve(id uint32) {
	if c.reserved == nil {
		c.reserved = make(map[uint32]struct{})
		c.ring = make([]uint32, MaxPending)
	}
	delete(c.reserved, c.ring[c.ringNext]) // gone already if it was used
	c.ring[c.ringNext] = id
	c.ringNext = (c.ringNext + 1) % MaxPending
	c.reserved[id] = struct{}{}
}

// nextID returns the ID after c.lastID. The count does not wrap around, so that no ID is used
// twice: past the largest ID, nextID returns ErrIDsExhausted. c.mu must be held.
func (c *Client) nextID() (uint32, error) {
	if c.lastID == math.MaxUint32 {
		return 0, ErrIDsExhausted
	}
	c.lastID++
	return c.lastID, nil
}

// claimID gives t the next ID if it has none. Otherwise it takes t's ID if NextID gave it out
// and no request has used it, or if it is above every ID given out, moving the count past it.
// It returns ErrIDUsed for any other ID. c.mu must be held.
func (c *Client) claimID(t *Transaction) error {
	if t.ID == 0 {
		var err error
		t.ID, err = c.nextID()
		return err
	}
	if _, ok := c.reserved[t.ID]; ok {
		delete(c.reserved, t.ID)
		return nil
	}
	if t.ID > c.lastID {
		c.lastID = t.ID
		return nil
	}
	return fmt.Errorf("%w: %d", ErrIDUsed, t.ID)
}
