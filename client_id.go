package hotline

import (
	"errors"
	"fmt"
	"math"
)

// ErrIDUsed is returned by Send and Do for a request whose ID may have been used before. Each ID
// is sent once, so that no reply, however late, can answer a request it was not sent for.
var ErrIDUsed = errors.New("hotline: request ID was used before")

// ErrIDsExhausted is returned by Send and Do once the client has given out every transaction ID,
// 1 to 4,294,967,295: no ID is used twice, so the client can send no more requests. Reconnect
// with a new client.
var ErrIDsExhausted = errors.New("hotline: transaction IDs exhausted")

// NextID returns a new transaction ID, for a request whose ID must be known before it is sent.
// IDs count up from 1 for each client. Send and Do give a request with ID 0 the next ID.
//
// Each ID is sent once. A request may carry an ID from NextID that no request has used, or an ID
// above every ID given out so far, which moves the count past it; Send and Do refuse any other
// with ErrIDUsed. An ID from NextID that is never sent lapses once MaxPending newer ones are
// given out. The count does not wrap around: once every ID is given out, NextID returns 0, which
// Send and Do answer with ErrIDsExhausted.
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
