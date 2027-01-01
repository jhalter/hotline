package hotline

import (
	"context"
	"errors"
)

// ClientHandler handles a transaction the client receives. A reply to a request sent with Send
// is dispatched under the type of that request. The transactions it returns are sent to the
// server.
//
// Serve runs handlers one at a time, and reads nothing from the server while one runs. A handler
// must therefore not call Do, which would wait for a reply that Serve cannot read until the
// handler returns. To follow up with a request, return it, send it with Send and handle its reply
// under its type, or call Do from a new goroutine.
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

// Serve reads transactions from the server and dispatches each, until reading fails or ctx
// ends. Either way it closes the client before returning. It returns the read error, which is
// io.EOF when the server closed the connection cleanly, or the context's error if ctx ended.
//
// Replies go to the Do call waiting for them; other replies and the server's own transactions
// go to the handler for their type. Serve runs handlers one at a time, in the order the server
// sent their transactions, and reads nothing more until each returns: see ClientHandler.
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
