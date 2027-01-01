package hotline

import (
	"context"
	"errors"
)

// ClientHandler handles an incoming transaction. A reply to [Client.Send]
// is dispatched under the original request's type. [Client.Serve] logs any
// handler error and sends the transactions the handler returns.
//
// Serve runs one handler at a time and pauses reading until the handler returns.
// Calling [Client.Do] synchronously here would block Serve from reading the reply.
// To request more information, return a request from the handler, use Send
// with a reply handler, or call Do from a separate goroutine.
type ClientHandler func(context.Context, *Client, *Transaction) ([]Transaction, error)

// HandleFunc registers handler for transactions of type tranType, replacing any handler
// registered before. It panics if handler is nil.
func (c *Client) HandleFunc(tranType TranType, handler ClientHandler) {
	if handler == nil {
		panic("hotline: nil handler")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handlers == nil {
		c.handlers = make(map[TranType]ClientHandler)
	}
	c.handlers[tranType] = handler
}

// lookupHandler returns the handler registered for tranType, or nil if there is none.
func (c *Client) lookupHandler(tranType TranType) ClientHandler {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.handlers[tranType]
}

// Serve reads transactions until a read fails or ctx ends, then closes the
// client. It returns the read error ([io.EOF] for a clean disconnect) or
// the context's error if ctx ended.
//
// Serve delivers replies to waiting [Client.Do] calls and dispatches other
// transactions to registered handlers in arrival order. See [ClientHandler]
// for how to send follow-up requests.
func (c *Client) Serve(ctx context.Context) error {
	c.mu.Lock()
	switch {
	case c.closed:
		c.mu.Unlock()
		return ErrClosed
	case c.serving:
		c.mu.Unlock()
		return errors.New("hotline: Serve is already running")
	}
	c.serving = true
	early := c.early
	c.early = nil
	c.mu.Unlock()
	defer func() { _ = c.Close() }()

	stop := context.AfterFunc(ctx, func() { _ = c.conn.Close() })
	defer stop()

	for _, t := range early {
		c.dispatch(ctx, t)
	}
	for {
		t, err := c.parts.Read(c.r)
		if err != nil {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return err
		}
		c.dispatch(ctx, t)
	}
}

// dispatch delivers t to the Do call waiting for it or to the handler for its type, and sends
// the transactions the handler returns.
func (c *Client) dispatch(ctx context.Context, t *Transaction) {
	if t.IsReply {
		c.mu.Lock()
		if ch, ok := c.waiters[t.ID]; ok {
			delete(c.waiters, t.ID)
			c.mu.Unlock()
			ch <- t
			return
		}
		typ, ok := c.pending[t.ID]
		delete(c.pending, t.ID)
		c.mu.Unlock()

		if !ok {
			c.logger.Debug("Reply to no pending request", "id", t.ID)
			return
		}
		t.Type = typ
	}

	handler := c.lookupHandler(t.Type)
	if handler == nil {
		c.logger.Debug("Unhandled transaction", "type", t.Type, "isReply", t.IsReply)
		return
	}

	c.logger.Debug("Received transaction", "type", t.Type, "isReply", t.IsReply)
	out, err := handler(ctx, c, t)
	if err != nil {
		c.logger.Error("Transaction handler failed", "type", t.Type, "err", err)
	}
	for _, o := range out {
		if err := c.Send(ctx, o); err != nil {
			c.logger.Error("Send handler's transaction", "type", o.Type, "err", err)
			return
		}
	}
}
