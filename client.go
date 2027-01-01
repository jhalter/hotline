package hotline

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"
)

// ErrClosed is returned by Client methods called after the client is closed.
var ErrClosed = errors.New("hotline: client closed")

// Config is what a client tells the server when it logs in.
type Config struct {
	// Capabilities offers optional extensions. Zero leaves the login unchanged.
	Capabilities Capabilities

	// Login and Password are the account's credentials. Use [GuestAccount] and an empty password
	// to log in as a guest.
	Login    string
	Password string

	// Username and IconID control how the user appears to others. An empty
	// Username omits both fields from the login. See [NewClient] for the
	// agreement exchange that follows.
	Username string
	IconID   uint16

	// Logger receives the client's logs. If nil, the client logs nothing.
	Logger *slog.Logger
}

// Client is a logged-in session created by [Dial] or [NewClient]. It is safe
// for concurrent use. A closed client cannot be reused.
//
// Register handlers with [Client.HandleFunc] before calling [Client.Serve].
// Serve dispatches any transactions received during login before reading more.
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
	pending  map[uint32]TranType          // requests sent with Send awaiting a reply, by ID
	waiters  map[uint32]chan *Transaction // Do calls awaiting a reply, by ID
	lastID   uint32
	reserved map[uint32]struct{} // IDs NextID gave out that no request has used yet
	ring     []uint32            // the IDs in reserved, oldest first from ringNext
	ringNext int
	closed   bool
	serving  bool

	writeSem chan struct{} // holds a token while a write is under way, serializing writes to conn
}

// maxEarlyTransactions is how many transactions a server may send before it replies to the login.
const maxEarlyTransactions = 16

// loginVersion is the client version sent with the login: 190, as the Hotline 1.9 client for the
// Mac sends. A login without a version looks like that of a 1.2.3 client.
const loginVersion = 190

// Dial connects to the server at address, a host and port, and logs in as [NewClient] does. If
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

// NewClient performs the handshake on conn, logs in with cfg and waits for
// the server's reply. Use [Client.LoginReply] to inspect the reply. Use
// [Dial] to open a plain TCP connection and log in in one step.
//
// The client reports version 190 (Hotline 1.9). Hotline Server 1.9.1 chooses
// the next step based on the name and icon in the login.
//
//   - With a nonempty Username and a nonzero IconID, the server admits the
//     user immediately. It still sends [TranShowAgreement] but rejects [TranAgreed].
//   - Otherwise, the server sends [TranShowAgreement] and waits for [TranAgreed]
//     with the user's name, icon and options. Sending anything else first
//     closes the connection.
//
// Servers before 1.5 report a version below 150 or omit it. If cfg has no
// Username, send [TranSetClientUserInfo] to those servers instead of TranAgreed.
//
// A refused login returns a *[ReplyError]. The context bounds the handshake
// and login. If ctx ends first, NewClient closes conn and returns the context's
// error. On other errors the caller is responsible for closing conn.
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

// Close closes the connection and unblocks [Client.Serve]. Subsequent calls
// to [Client.Send] and [Client.Do] return [ErrClosed]. Closing a closed client
// does nothing.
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
