package hotline

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// discardClient returns a client whose writes are read and discarded.
func discardClient(t *testing.T) *Client {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() { _ = serverConn.Close() })
	go func() { _, _ = io.Copy(io.Discard, serverConn) }()
	return clientWithConn(t, clientConn)
}

func clientWithConn(t *testing.T, conn net.Conn) *Client {
	t.Helper()
	c := &Client{conn: conn, logger: slog.New(slog.DiscardHandler), done: make(chan struct{}), writeSem: make(chan struct{}, 1)}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestClient_HandleFunc_rejectsNil(t *testing.T) {
	c := discardClient(t)
	called := false
	c.HandleFunc(TranChatMsg, func(context.Context, *Client, *Transaction) ([]Transaction, error) {
		called = true
		return nil, nil
	})

	require.PanicsWithValue(t, "hotline: nil handler", func() {
		c.HandleFunc(TranChatMsg, nil)
	})
	c.dispatch(t.Context(), &Transaction{Type: TranChatMsg})
	assert.True(t, called, "the original handler remains registered")
}

type testWriteConn struct {
	net.Conn
	fail    func(time.Time) error
	started chan struct{}
}

func (c testWriteConn) SetWriteDeadline(deadline time.Time) error {
	if c.fail != nil {
		if err := c.fail(deadline); err != nil {
			return err
		}
	}
	return c.Conn.SetWriteDeadline(deadline)
}

func (c testWriteConn) Write(b []byte) (int, error) {
	if c.started != nil {
		close(c.started)
	}
	return c.Conn.Write(b)
}

func TestClient_writeDeadlineErrors(t *testing.T) {
	deadlineErr := errors.New("write deadline unsupported")
	reject := func(time.Time) error { return deadlineErr }
	req := NewTransaction(TranGetMsgs)

	t.Run("setup fails before writing", func(t *testing.T) {
		c := discardClient(t)
		started := make(chan struct{})
		c.conn = testWriteConn{Conn: c.conn, fail: reject, started: started}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := c.Do(ctx, req)
		require.ErrorIs(t, err, deadlineErr)
		require.Zero(t, outstanding(c))
		select {
		case <-started:
			t.Fatal("wrote a request without its deadline")
		default:
		}
		require.NoError(t, c.Send(t.Context(), req), "a write without a deadline still works")
	})

	t.Run("cancellation closes a blocked connection", func(t *testing.T) {
		conn, peer := net.Pipe()
		t.Cleanup(func() { _ = peer.Close() })
		started := make(chan struct{})
		c := clientWithConn(t, testWriteConn{Conn: conn, fail: reject, started: started})
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		done := make(chan error, 1)
		go func() { done <- c.Send(ctx, req) }()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("Send did not start writing")
		}
		cause := errors.New("stop writing")
		cancel(cause)
		select {
		case err := <-done:
			require.ErrorIs(t, err, cause)
		case <-time.After(5 * time.Second):
			t.Fatal("cancellation did not unblock Send")
		}
		require.ErrorIs(t, c.Send(t.Context(), req), ErrClosed)
	})

	t.Run("a failed reset closes the client", func(t *testing.T) {
		c := discardClient(t)
		c.conn = testWriteConn{Conn: c.conn, fail: func(deadline time.Time) error {
			if deadline.IsZero() {
				return deadlineErr
			}
			return nil
		}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		require.ErrorIs(t, c.Send(ctx, req), deadlineErr)
		require.ErrorIs(t, c.Send(t.Context(), req), ErrClosed)
	})
}

func pendingCount(c *Client) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

// A request with no handler for its type, whose reply would be dropped, is not remembered, so
// requests that get no reply, such as chat, do not pile up.
func TestClient_Send_remembersOnlyHandledRequests(t *testing.T) {
	c := discardClient(t)
	for range 10 {
		require.NoError(t, c.Send(t.Context(), NewTransaction(TranChatSend)))
	}
	assert.Equal(t, 0, pendingCount(c))

	c.HandleFunc(TranGetMsgs, func(context.Context, *Client, *Transaction) ([]Transaction, error) { return nil, nil })
	require.NoError(t, c.Send(t.Context(), NewTransaction(TranGetMsgs)))
	assert.Equal(t, 1, pendingCount(c))
}

// fill sends tracked requests until n await a reply.
func fill(t *testing.T, c *Client, n int) {
	t.Helper()
	for pendingCount(c) < n {
		require.NoError(t, c.Send(t.Context(), NewTransaction(TranGetMsgs)))
	}
}

func outstanding(c *Client) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.outstanding()
}

// pendingDo returns once Do has written its request and is waiting for a reply.
func pendingDo(ctx context.Context, t *testing.T, c *Client, id uint32) <-chan error {
	t.Helper()
	started := make(chan struct{})
	conn := c.conn
	c.conn = testWriteConn{Conn: conn, started: started}
	done := make(chan error, 1)
	go func() {
		_, err := c.Do(ctx, Transaction{Type: TranGetMsgs, ID: id})
		done <- err
	}()

	// Write runs with the slot held. Take it after Write starts to wait for
	// the request's bookkeeping to finish before restoring the connection.
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("Do returned before writing: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Do did not start writing")
	}
	c.writeSem <- struct{}{}
	c.conn = conn
	<-c.writeSem
	return done
}

// Client.write evaluates ctx.Done when it enters the select for the write
// slot. Each caller gets its own signal so both waits can be observed.
type writeWaitContext struct {
	context.Context
	notify func()
}

func (c writeWaitContext) Done() <-chan struct{} {
	c.notify()
	return c.Context.Done()
}

func observeWriteWait(ctx context.Context) (context.Context, <-chan struct{}) {
	waiting := make(chan struct{})
	return writeWaitContext{ctx, sync.OnceFunc(func() { close(waiting) })}, waiting
}

// Past MaxPending requests awaiting a reply, Send and Do refuse more with ErrTooManyPending, and
// accept them again once a reply comes. A Send whose reply goes to no handler is not counted.
func TestClient_limitsPendingRequests(t *testing.T) {
	c := discardClient(t)
	c.HandleFunc(TranGetMsgs, func(context.Context, *Client, *Transaction) ([]Transaction, error) { return nil, nil })
	fill(t, c, MaxPending)

	require.ErrorIs(t, c.Send(t.Context(), NewTransaction(TranGetMsgs)), ErrTooManyPending)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second) // a Do that is not refused waits
	defer cancel()
	_, err := c.Do(ctx, NewTransaction(TranGetUserNameList))
	require.ErrorIs(t, err, ErrTooManyPending)
	require.NoError(t, c.Send(t.Context(), NewTransaction(TranChatSend)), "no reply to track")
	assert.Equal(t, MaxPending, pendingCount(c))

	c.mu.Lock()
	var answered uint32
	for id := range c.pending {
		answered = id
		break
	}
	c.mu.Unlock()
	c.dispatch(t.Context(), &Transaction{IsReply: true, ID: answered})
	require.NoError(t, c.Send(t.Context(), NewTransaction(TranGetMsgs)), "a reply makes room")
}

// A Do that gives up stops counting toward MaxPending, and its ID is not used again, so the late
// reply answers no request.
func TestClient_abandonedDoFreesItsPlace(t *testing.T) {
	c := discardClient(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := pendingDo(ctx, t, c, 77)
	require.Equal(t, 1, outstanding(c))
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	assert.Equal(t, 0, outstanding(c))
	assert.ErrorIs(t, c.Send(t.Context(), Transaction{Type: TranGetMsgs, ID: 77}), ErrIDUsed)
}

// An ID from NextID that is never sent lapses once MaxPending newer ones are given out, so
// unsent IDs cannot pile up; sending a lapsed ID is refused.
func TestClient_unsentIDsLapse(t *testing.T) {
	c := discardClient(t)
	first := c.NextID()
	for range MaxPending - 1 {
		c.NextID()
	}
	last := c.NextID() // the first lapses
	c.mu.Lock()
	assert.Len(t, c.reserved, MaxPending)
	c.mu.Unlock()
	assert.ErrorIs(t, c.Send(t.Context(), Transaction{Type: TranChatSend, ID: first}), ErrIDUsed)
	assert.NoError(t, c.Send(t.Context(), Transaction{Type: TranChatSend, ID: last}))
}

// A Do giving up while a Send waits to write, and that Send then failing, leave every other
// request awaiting its reply.
func TestClient_mixedCancellationKeepsEveryRequest(t *testing.T) {
	c := discardClient(t)
	c.HandleFunc(TranGetMsgs, func(context.Context, *Client, *Transaction) ([]Transaction, error) { return nil, nil })
	fill(t, c, MaxPending-1)
	c.mu.Lock()
	before := make(map[uint32]bool, len(c.pending))
	for id := range c.pending {
		before[id] = true
	}
	c.mu.Unlock()

	ctx, cancel := context.WithCancel(t.Context())
	doGaveUp := pendingDo(ctx, t, c, 999_999)
	require.Equal(t, MaxPending, outstanding(c))

	c.writeSem <- struct{}{} // a write is under way
	sendCtx, cancelSend := context.WithCancel(t.Context())
	sendCtx, waiting := observeWriteWait(sendCtx)
	sent := make(chan error, 1)
	go func() { sent <- c.Send(sendCtx, NewTransaction(TranGetMsgs)) }()
	<-waiting
	cancel()
	require.ErrorIs(t, <-doGaveUp, context.Canceled)
	cancelSend()
	require.ErrorIs(t, <-sent, context.Canceled)
	<-c.writeSem

	assert.Equal(t, MaxPending-1, outstanding(c), "the Do that gave up no longer counts")
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range before {
		_, ok := c.pending[id]
		assert.True(t, ok, "missing ID %d", id)
	}
}

// The ID count does not wrap around: once the largest ID is used, requests needing a new ID are
// refused, and an ID used before stays refused.
func TestClient_IDsAreExhaustedNotReused(t *testing.T) {
	c := discardClient(t)
	require.NoError(t, c.Send(t.Context(), Transaction{Type: TranChatSend, ID: 42}))
	require.NoError(t, c.Send(t.Context(), Transaction{Type: TranChatSend, ID: math.MaxUint32}))

	require.ErrorIs(t, c.Send(t.Context(), NewTransaction(TranChatSend)), ErrIDsExhausted)
	_, err := c.Do(t.Context(), NewTransaction(TranGetMsgs))
	require.ErrorIs(t, err, ErrIDsExhausted)
	assert.Zero(t, c.NextID())

	ctx, cancel := context.WithTimeout(t.Context(), time.Second) // a Do not refused would wait
	defer cancel()
	_, err = c.Do(ctx, Transaction{Type: TranGetMsgs, ID: 42})
	require.ErrorIs(t, err, ErrIDUsed)
}

// A request waiting for another write to finish is not yet recorded as awaiting a reply, so a
// write that finishes meanwhile cannot forget a sent request on its account, and a wait that ends
// in cancellation leaves nothing to undo.
func TestClient_requestsAreRecordedOnlyWhenWritten(t *testing.T) {
	c := discardClient(t)
	c.HandleFunc(TranGetMsgs, func(context.Context, *Client, *Transaction) ([]Transaction, error) { return nil, nil })
	require.NoError(t, c.Send(t.Context(), NewTransaction(TranGetMsgs)))

	c.writeSem <- struct{}{} // another write is under way
	ctx, cancel := context.WithCancel(t.Context())
	sendCtx, sendWaiting := observeWriteWait(ctx)
	doCtx, doWaiting := observeWriteWait(ctx)
	sent := make(chan error, 2)
	go func() { sent <- c.Send(sendCtx, NewTransaction(TranGetMsgs)) }()
	go func() { _, err := c.Do(doCtx, NewTransaction(TranGetMsgs)); sent <- err }()
	<-sendWaiting
	<-doWaiting

	assert.Equal(t, 1, pendingCount(c), "a Send waiting to write is not pending")
	c.mu.Lock()
	assert.Empty(t, c.waiters, "a Do waiting to write is not waiting for a reply")
	c.mu.Unlock()

	cancel()
	require.ErrorIs(t, <-sent, context.Canceled)
	require.ErrorIs(t, <-sent, context.Canceled)
	<-c.writeSem
	assert.Equal(t, 1, pendingCount(c))
}
