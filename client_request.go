package hotline

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"
)

// ErrTooManyPending means [MaxPending] requests already await replies.
// The caller can retry after another request completes.
var ErrTooManyPending = errors.New("hotline: too many requests await a reply")

// MaxPending limits the combined number of [Client.Do] calls waiting for
// replies and [Client.Send] requests with registered reply handlers.
const MaxPending = 4096

// Send writes t to the server. A request with ID 0 gets the next ID.
// If a handler is registered for its type when the request is sent,
// [Client.Serve] dispatches the reply to the current handler for that type.
// Otherwise the client drops the reply without reserving a pending slot.
//
// Send returns [ErrIDUsed] for an ID that may have been used before
// (see [Client.NextID]) and [ErrTooManyPending] if tracking another reply
// would exceed [MaxPending]. In either case Send writes nothing.
//
// The context bounds both the wait for a previous write and the write itself.
// If the connection refuses the deadline, Send returns the error without writing.
// Cancellation before any bytes are written leaves the client open if the
// connection can interrupt the write and clear its deadline.
//
// Send closes the client on a partial write, any other write error, or a
// failure to interrupt the write or clear the deadline. If the write succeeds
// but clearing the deadline fails, the returned error says t was sent.
func (c *Client) Send(ctx context.Context, t Transaction) error {
	tracked := false
	register := func(t *Transaction) error {
		if t.IsReply {
			return nil
		}
		_, tracked = c.handlers[t.Type]
		if tracked && c.outstanding() >= MaxPending {
			return ErrTooManyPending
		}
		if err := c.claimID(t); err != nil {
			return err
		}
		if tracked {
			c.addPending(t.ID, t.Type)
		}
		return nil
	}
	done := func(t *Transaction, err error) {
		// Only the writer holding the write slot records requests, so the entry is t's.
		if tracked && err != nil {
			delete(c.pending, t.ID)
		}
	}
	return c.write(ctx, &t, register, done)
}

// addPending remembers that the request id, of type typ, awaits a reply. c.mu must be held.
func (c *Client) addPending(id uint32, typ TranType) {
	if c.pending == nil {
		c.pending = make(map[uint32]TranType)
	}
	c.pending[id] = typ
}

// outstanding returns how many requests await a reply. c.mu must be held.
func (c *Client) outstanding() int {
	return len(c.pending) + len(c.waiters)
}

// Do sends t and waits for the matching reply. It returns the reply directly,
// bypassing registered handlers. If the server rejects the request, Do returns
// both the reply and a *[ReplyError].
//
// [Client.Serve] must be running to read the reply. Calling Do synchronously
// from a [ClientHandler] prevents Serve from reading it.
//
// If ctx ends or the client closes, Do returns the context's error or [ErrClosed]
// unless the reply has already arrived. Later replies are dropped. The same
// write deadlines, ID rules and pending request limit apply as for [Client.Send].
func (c *Client) Do(ctx context.Context, t Transaction) (*Transaction, error) {
	if t.IsReply {
		return nil, errors.New("hotline: Do sends requests, not replies")
	}
	ch := make(chan *Transaction, 1)
	register := func(t *Transaction) error {
		if c.outstanding() >= MaxPending {
			return ErrTooManyPending
		}
		if err := c.claimID(t); err != nil {
			return err
		}
		if c.waiters == nil {
			c.waiters = make(map[uint32]chan *Transaction)
		}
		c.waiters[t.ID] = ch
		return nil
	}
	done := func(t *Transaction, err error) {
		if err != nil && c.waiters[t.ID] == ch {
			delete(c.waiters, t.ID)
		}
	}
	if err := c.write(ctx, &t, register, done); err != nil {
		return nil, err
	}

	var err error
	select {
	case reply := <-ch:
		return reply, reply.Err()
	case <-ctx.Done():
		err = context.Cause(ctx)
	case <-c.done:
		err = ErrClosed
	}
	if reply, ok := c.giveUp(t, ch); ok {
		return reply, reply.Err()
	}
	return nil, err
}

// giveUp stops a Do waiting on ch for the reply to t. If the reply has already been dispatched,
// giveUp returns it. A reply that comes later answers no request, since t's ID is not used again,
// and is dropped.
func (c *Client) giveUp(t Transaction, ch chan *Transaction) (*Transaction, bool) {
	c.mu.Lock()
	if c.waiters[t.ID] != ch {
		// dispatch has taken the wait and is delivering the reply.
		c.mu.Unlock()
		return <-ch, true
	}
	delete(c.waiters, t.ID)
	c.mu.Unlock()
	return nil, false
}

// write writes t to the connection within ctx, after waiting within ctx for the write slot,
// which it holds until the write's bookkeeping is done. With the slot held and c.mu locked,
// register runs before the write, to give t its ID and record what awaits its reply, and can
// refuse the write; done runs after it with its result. Requests are thus recorded in the order
// they are written, and only once they are about to be.
func (c *Client) write(ctx context.Context, t *Transaction, register func(*Transaction) error, done func(*Transaction, error)) error {
	select {
	case c.writeSem <- struct{}{}:
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-c.done:
		return ErrClosed
	}
	defer func() { <-c.writeSem }()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	if err := register(t); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	err := c.writeHeld(ctx, *t)
	c.mu.Lock()
	done(t, err)
	c.mu.Unlock()
	return err
}

// writeHeld encodes t and writes it to the connection within ctx. The caller holds the write
// slot until the deadline has been cleared or the connection closed.
func (c *Client) writeHeld(ctx context.Context, t Transaction) error {
	b, err := t.MarshalBinary()
	if err != nil {
		return fmt.Errorf("encode transaction: %w", err)
	}

	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline {
		if err := c.conn.SetWriteDeadline(deadline); err != nil {
			if errors.Is(err, net.ErrClosed) {
				return ErrClosed
			}
			return fmt.Errorf("set write deadline: %w", err)
		}
	}
	// A deadline in the past interrupts a write that is under way when ctx ends.
	interrupted := make(chan bool, 1)
	stop := context.AfterFunc(ctx, func() {
		err := c.conn.SetWriteDeadline(time.Unix(1, 0))
		if err != nil {
			// Closing the connection is the only remaining way to unblock Write.
			_ = c.Close()
		}
		interrupted <- err == nil
	})
	n, err := c.conn.Write(b)
	if hasDeadline && errors.Is(err, os.ErrDeadlineExceeded) && !time.Now().Before(deadline) {
		// The write deadline may fire just before ctx's timer.
		<-ctx.Done()
	}
	resetDeadline := hasDeadline
	if !stop() {
		// Wait for the callback. Only a connection it left open needs a reset.
		resetDeadline = <-interrupted
	}
	if resetDeadline {
		if resetErr := c.conn.SetWriteDeadline(time.Time{}); resetErr != nil {
			// A stale deadline could break the next write. Preserve any write error.
			_ = c.Close()
			if err == nil {
				return fmt.Errorf("transaction sent but could not clear write deadline: %w", resetErr)
			}
		}
	}
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			if n == 0 {
				return cause
			}
			err = cause
		}
		_ = c.Close()
		if errors.Is(err, net.ErrClosed) {
			return ErrClosed
		}
		return fmt.Errorf("send transaction: %w", err)
	}

	c.logger.Debug("Sent transaction", "type", t.Type, "isReply", t.IsReply, "bytes", len(b))
	return nil
}
