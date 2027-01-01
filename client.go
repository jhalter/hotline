package hotline

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"os"
	"sync"
	"time"
)

// ErrClosed is returned by Client methods called after the client is closed.
var ErrClosed = errors.New("hotline: client closed")

// ErrIDUsed is returned by Send and Do for a request whose ID may have been used before. Each ID
// is sent once, so that no reply, however late, can answer a request it was not sent for.
var ErrIDUsed = errors.New("hotline: request ID was used before")

// ErrIDsExhausted is returned by Send and Do once the client has given out every transaction ID,
// 1 to 4,294,967,295: no ID is used twice, so the client can send no more requests. Reconnect
// with a new client.
var ErrIDsExhausted = errors.New("hotline: transaction IDs exhausted")

// ErrTooManyPending is returned by Send and Do when MaxPending requests already await a reply.
// A request is sent again once replies have come for others.
var ErrTooManyPending = errors.New("hotline: too many requests await a reply")

// Config is what a client tells the server when it logs in.
type Config struct {
	// Capabilities offers optional extensions. Zero leaves the login unchanged.
	Capabilities Capabilities

	// Login and Password are the account's credentials. Use GuestAccount and an empty password
	// to log in as a guest.
	Login    string
	Password string

	// Username and IconID are how the user appears to others. With both, the client logs in as
	// clients before 1.5 do, and the server lets the user in at once. Without a Username, it logs
	// in as later clients do: the login leaves out both, and the client gives them in TranAgreed,
	// or in TranSetClientUserInfo to a server from before 1.5. See NewClient.
	Username string
	IconID   uint16

	// Logger receives the client's logs. If nil, the client logs nothing.
	Logger *slog.Logger
}

// Client is a logged-in session with a Hotline server, made by Dial or NewClient. It is safe for
// concurrent use. A client lasts as long as its connection: once closed, it cannot be reused.
//
// Nothing is read from the server until Serve runs. Register handlers with HandleFunc before
// calling Serve: transactions the server sent during login are dispatched when Serve starts.
type Client struct {
	conn         net.Conn
	r            *bufio.Reader        // reads conn; used only by NewClient and then Serve
	parts        TransactionAssembler // joins what r brings in parts; used as r is
	logger       *slog.Logger
	loginReply   *Transaction
	capabilities Capabilities
	early        []*Transaction // transactions received during login, for Serve to dispatch
	done         chan struct{}  // closed by Close

	mu       sync.Mutex // guards the fields below
	handlers map[TranType]ClientHandler
	pending  map[uint32]pendingRequest    // requests sent with Send awaiting a reply, by ID
	waiters  map[uint32]chan *Transaction // Do calls awaiting a reply, by ID
	lastID   uint32
	reserved map[uint32]struct{} // IDs NextID gave out that no request has used yet
	ring     []uint32            // the IDs in reserved, oldest first from ringNext
	ringNext int
	closed   bool
	serving  bool

	writeSem chan struct{} // holds a token while a write is under way, serializing writes to conn
}

// ClientHandler handles a transaction the client receives. A reply to a request sent with Send
// is dispatched under the type of that request. The transactions it returns are sent to the
// server.
//
// Serve runs handlers one at a time, and reads nothing from the server while one runs. A handler
// must therefore not call Do, which would wait for a reply that Serve cannot read until the
// handler returns. To follow up with a request, return it, send it with Send and handle its reply
// under its type, or call Do from a new goroutine.
type ClientHandler func(context.Context, *Client, *Transaction) ([]Transaction, error)

// MaxPending is how many requests may await a reply at once: requests sent with Send whose type
// has a handler, and Do calls waiting for their replies. Past it, Send and Do return
// ErrTooManyPending.
const MaxPending = 4096

// maxEarlyTransactions is how many transactions a server may send before it replies to the login.
const maxEarlyTransactions = 16

// loginVersion is the client version sent with the login: 190, as the Hotline 1.9 client for the
// Mac sends. A login without a version looks like that of a 1.2.3 client.
const loginVersion = 190

// Dial connects to the server at address, a host and port, and logs in as NewClient does. If
// it fails, it closes the connection it opened.
func Dial(ctx context.Context, address string, cfg Config) (*Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", address, err)
	}
	c, err := NewClient(ctx, conn, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// NewClient performs the session handshake on conn, logs in with cfg and waits for the server's
// reply to the login, which LoginReply returns. Use it for a connection that needs more than
// Dial gives, such as TLS or a wrapper of your own.
//
// The login gives the client's version as 190, that of Hotline 1.9. What comes next depends on
// cfg, as Hotline Server 1.9.1 takes the user's name in one of two ways:
//
//   - With a Username and an IconID other than 0, the user is in once the server accepts the
//     login. The server still sends TranShowAgreement, but refuses TranAgreed as an unknown
//     transaction.
//   - Without either, the server sends TranShowAgreement and waits for TranAgreed, which gives
//     the user's name, icon and options. It closes the connection if anything else is sent first.
//
// A server from before 1.5, whose reply to the login has no version or one below 150, does not
// know TranAgreed: if cfg has no Username, send it TranSetClientUserInfo instead.
//
// If the server refuses the login, NewClient returns its reply's error, a *ReplyError. ctx bounds
// the handshake and login: its deadline applies to conn while they run, and if ctx ends first,
// NewClient closes conn and returns the context's error. After other errors, closing conn is
// left to the caller.
func NewClient(ctx context.Context, conn net.Conn, cfg Config) (*Client, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	c := &Client{
		conn:     conn,
		r:        bufio.NewReader(conn),
		logger:   logger,
		done:     make(chan struct{}),
		writeSem: make(chan struct{}, 1),
	}

	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })

	err := c.login(cfg)

	if hasDeadline && errors.Is(err, os.ErrDeadlineExceeded) {
		// The connection's deadline is ctx's, so ctx is ending too: report that.
		<-ctx.Done()
	}
	if !stop() || (err != nil && ctx.Err() != nil) {
		// ctx ended first, so its end is the reason the login failed.
		return nil, fmt.Errorf("login: %w", context.Cause(ctx))
	}
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return c, nil
}

// login performs the handshake, sends the login and reads until the server replies to it.
func (c *Client) login(cfg Config) error {
	if err := clientHandshake(c.conn, c.r); err != nil {
		return err
	}

	req := NewTransaction(
		TranLogin,
		NewField(FieldUserLogin, Obfuscate([]byte(cfg.Login))),
		NewField(FieldUserPassword, Obfuscate([]byte(cfg.Password))),
		NewField(FieldVersion, binary.BigEndian.AppendUint16(nil, loginVersion)),
	)
	if cfg.Capabilities != 0 {
		req.Fields = append(req.Fields, cfg.Capabilities.Field())
	}
	// Hotline Server 1.9.1 takes a login with both a name and an icon other than 0 as that of a
	// client from before 1.5, which never sends TranAgreed.
	if cfg.Username != "" {
		req.Fields = append(req.Fields,
			NewField(FieldUserName, []byte(cfg.Username)),
			NewField(FieldUserIconID, binary.BigEndian.AppendUint16(nil, cfg.IconID)),
		)
	}
	req.ID, _ = c.nextID() // the first ID: NewClient has not returned, so nothing else uses c
	b, err := req.MarshalBinary()
	if err != nil {
		return fmt.Errorf("encode login: %w", err)
	}
	if _, err := c.conn.Write(b); err != nil {
		return fmt.Errorf("send login: %w", err)
	}

	for {
		t, err := c.parts.Read(c.r)
		if err != nil {
			return fmt.Errorf("read login reply: %w", err)
		}
		if t.IsReply && t.ID == req.ID {
			t.Type = TranLogin
			c.loginReply = t
			c.capabilities = cfg.Capabilities & LoginCapabilities(t)
			return t.Err()
		}
		if len(c.early) == maxEarlyTransactions {
			return fmt.Errorf("server sent more than %d transactions without replying to the login", maxEarlyTransactions)
		}
		c.early = append(c.early, t)
	}
}

// Capabilities returns the extensions both peers agreed to at login.
func (c *Client) Capabilities() Capabilities { return c.capabilities }

// LoginReply returns the server's reply to the login. Its fields can include the server's
// version, name and banner. Do not modify it.
func (c *Client) LoginReply() *Transaction {
	return c.loginReply
}

// RemoteAddr returns the server's address.
func (c *Client) RemoteAddr() net.Addr {
	return c.conn.RemoteAddr()
}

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

// pendingRequest is a request sent with Send that awaits a reply.
type pendingRequest struct {
	typ TranType
}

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

// ClientHandshake is the handshake a client sends after connecting: the protocol "TRTP", the
// sub-protocol "HOTL", version 1 and sub-version 2.
const ClientHandshake = "TRTPHOTL\x00\x01\x00\x02"

// ServerHandshake is a server's reply to a valid handshake: the protocol and a zero error code.
const ServerHandshake = "TRTP\x00\x00\x00\x00"

// clientHandshake performs the client side of the session handshake, writing to w and reading
// the reply from r.
func clientHandshake(w io.Writer, r io.Reader) error {
	if _, err := io.WriteString(w, ClientHandshake); err != nil {
		return fmt.Errorf("write handshake: %w", err)
	}

	reply := make([]byte, len(ServerHandshake))
	if _, err := io.ReadFull(r, reply); err != nil {
		return fmt.Errorf("read handshake reply: %w", err)
	}
	if string(reply) != ServerHandshake {
		// In the case of an error, client and server close the connection.
		return fmt.Errorf("unexpected handshake response: %x", reply)
	}
	return nil
}

// Send writes t to the server. A request with ID 0 is given the next ID. If a handler is
// registered for t's type when Send is called, the request's reply is later dispatched to it;
// otherwise the reply is dropped, so a request that gets no reply, such as TranChatSend, leaves
// nothing behind. Send returns ErrIDUsed, sending nothing, for a request whose ID may have been
// used before (see NextID), and ErrTooManyPending if its reply is to be dispatched and MaxPending
// requests already await theirs.
//
// ctx bounds the wait for any write under way and the write itself. If the connection refuses
// ctx's deadline, Send returns the error without writing. If ctx ends before any of t is
// written, Send returns the context's error and the client stays open unless the connection
// fails to interrupt the write or clear the deadline. Either failure closes the client, as
// does a partial write or any other write error. A deadline reset error after a successful
// write means t was sent.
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
		c.pending = make(map[uint32]pendingRequest)
	}
	c.pending[id] = pendingRequest{typ: typ}
}

// outstanding returns how many requests await a reply. c.mu must be held.
func (c *Client) outstanding() int {
	return len(c.pending) + len(c.waiters)
}

// Do sends the request t and waits for the server's reply, which it returns instead of
// dispatching it to a handler. A request with ID 0 is given the next ID. If the reply is an
// error, Do returns the reply and its error, a *ReplyError.
//
// The reply is read by Serve, so Do waits until ctx ends unless Serve is running, and must not
// be called from a handler, which Serve waits for before reading on. If ctx ends or
// the client closes first, Do returns the context's error or ErrClosed, unless the reply has
// already arrived; a reply that arrives later is dropped. Do returns ErrIDUsed, sending nothing,
// for an ID that may have been used before (see NextID), and ErrTooManyPending if MaxPending
// requests await a reply. ctx bounds the write as it does for Send.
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
		req, ok := c.pending[t.ID]
		delete(c.pending, t.ID)
		c.mu.Unlock()

		if !ok {
			c.logger.Debug("Reply to no pending request", "id", t.ID)
			return
		}
		t.Type = req.typ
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

// Close closes the connection. Afterwards Send and Do return ErrClosed, and Serve returns.
// Closing a closed client does nothing.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.pending = nil
	close(c.done)
	c.mu.Unlock()
	return c.conn.Close()
}

// ReplyError is an error reply from the server.
type ReplyError struct {
	Code uint32 // The reply's error code, never 0
	Text string // The reply's FieldError, as the server sent it: it may not be UTF-8
}

// Error returns the server's error text, or the error code when the server sent no text.
func (e *ReplyError) Error() string {
	if e.Text == "" {
		return fmt.Sprintf("server error %d", e.Code)
	}
	return "server error: " + e.Text
}

// Err returns the transaction's error as a *ReplyError, or nil if its error code is 0.
func (t *Transaction) Err() error {
	if t.ErrorCode == 0 {
		return nil
	}
	return &ReplyError{Code: t.ErrorCode, Text: string(t.Field(FieldError).Data)}
}
