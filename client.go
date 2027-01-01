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
