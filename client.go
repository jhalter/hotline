package hotline

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"
)

// ErrNotConnected is returned by Client methods that need a connection when the client has none.
var ErrNotConnected = errors.New("not connected")

// Client is a Hotline client session.
//
// The exported fields configure the client; set them before calling Connect or Login. A zero
// Client is ready to use.
type Client struct {
	// Username and IconID identify the user to the server at login.
	Username string
	IconID   uint16

	// Logger receives the client's logs. If nil, the client logs nothing.
	Logger *slog.Logger

	// DialContext opens the connection for Connect. If nil, Connect uses a net.Dialer. Set it to
	// add TLS, a proxy or a custom resolver.
	DialContext func(ctx context.Context, network, address string) (net.Conn, error)

	// KeepAlive is the interval between the keepalive transactions the client sends once logged
	// in. If zero, a default of five minutes is used. If negative, the client sends none.
	KeepAlive time.Duration

	mu       sync.Mutex // guards the fields below
	conn     net.Conn
	handlers map[TranType]ClientHandler
	pending  map[[4]byte]TranType // types of sent requests awaiting a reply, by transaction ID
	done     chan struct{}        // closed by Disconnect to stop the keepalive

	writeMu sync.Mutex // serializes writes to conn
}

// ClientHandler handles a transaction the client receives. A reply is dispatched under the type
// of the request it answers. The transactions it returns are sent to the server.
type ClientHandler func(context.Context, *Client, *Transaction) ([]Transaction, error)

// NewClient returns a client that logs in as username and logs to logger, which may be nil.
func NewClient(username string, logger *slog.Logger) *Client {
	return &Client{Username: username, Logger: logger}
}

// HandleFunc registers handler for transactions of type tranType, replacing any handler
// registered before.
func (c *Client) HandleFunc(tranType TranType, handler ClientHandler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handlers == nil {
		c.handlers = make(map[TranType]ClientHandler)
	}
	c.handlers[tranType] = handler
}

// Handler returns the handler registered for tranType, or nil if there is none.
func (c *Client) Handler(tranType TranType) ClientHandler {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.handlers[tranType]
}

func (c *Client) logger() *slog.Logger {
	if c.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return c.Logger
}

// Connect dials address, then performs the handshake and login as Login does. ctx bounds the
// dial, handshake and login.
func (c *Client) Connect(ctx context.Context, address, login, password string) error {
	dial := c.DialContext
	if dial == nil {
		var d net.Dialer
		dial = d.DialContext
	}
	conn, err := dial(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("dial %s: %w", address, err)
	}
	if err := c.Login(ctx, conn, login, password); err != nil {
		_ = conn.Close()
		return err
	}
	return nil
}

// Login makes conn the client's connection, performs the session handshake on it and sends the
// login request with the client's Username and IconID. It does not wait for the server's reply,
// which is dispatched to the TranLogin handler. Once logged in, the client sends a keepalive
// every KeepAlive until Disconnect.
//
// ctx bounds the handshake and login: its deadline applies to the connection while they run,
// and if ctx ends first, Login closes conn and returns the context's error.
func (c *Client) Login(ctx context.Context, conn net.Conn, login, password string) error {
	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })

	c.SetConn(conn)
	err := clientHandshake(conn)
	if err == nil {
		err = c.Send(NewTransaction(
			TranLogin, [2]byte{0, 0},
			NewField(FieldUserName, []byte(c.Username)),
			NewField(FieldUserIconID, binary.BigEndian.AppendUint16(nil, c.IconID)),
			NewField(FieldUserLogin, EncodeString([]byte(login))),
			NewField(FieldUserPassword, EncodeString([]byte(password))),
		))
		if err != nil {
			err = fmt.Errorf("send login: %w", err)
		}
	}

	if hasDeadline && errors.Is(err, os.ErrDeadlineExceeded) {
		// The connection's deadline is ctx's, so ctx is ending too: report that.
		<-ctx.Done()
	}
	if !stop() || (err != nil && ctx.Err() != nil) {
		// ctx ended first, so its end is the reason the login failed.
		return fmt.Errorf("login: %w", context.Cause(ctx))
	}
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Time{})

	interval := c.KeepAlive
	if interval == 0 {
		interval = defaultKeepAlive
	}
	if interval > 0 {
		done := make(chan struct{})
		c.mu.Lock()
		c.stopKeepAliveLocked()
		c.done = done
		c.mu.Unlock()
		go c.keepalive(done, interval)
	} else {
		c.mu.Lock()
		c.stopKeepAliveLocked()
		c.mu.Unlock()
	}

	return nil
}

// SetConn makes conn the client's connection without a handshake or login: for a connection
// that has completed them some other way, or for tests.
func (c *Client) SetConn(conn net.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn = conn
}

// Conn returns the client's connection, or nil if it has none.
func (c *Client) Conn() net.Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn
}

const defaultKeepAlive = 5 * time.Minute

// stopKeepAliveLocked stops the running keepalive, if any. The caller must hold c.mu.
func (c *Client) stopKeepAliveLocked() {
	if c.done != nil {
		close(c.done)
		c.done = nil
	}
}

func (c *Client) keepalive(done <-chan struct{}, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			_ = c.Send(NewTransaction(TranKeepAlive, [2]byte{}))
		case <-done:
			return
		}
	}
}

// ClientHandshake is the handshake a client sends after connecting.
var ClientHandshake = []byte{
	0x54, 0x52, 0x54, 0x50, // TRTP
	0x48, 0x4f, 0x54, 0x4c, // HOTL
	0x00, 0x01,
	0x00, 0x02,
}

// ServerHandshake is a server's reply to a valid handshake.
var ServerHandshake = []byte{
	0x54, 0x52, 0x54, 0x50, // TRTP
	0x00, 0x00, 0x00, 0x00, // ErrorCode
}

// clientHandshake performs the client side of the session handshake.
func clientHandshake(rw io.ReadWriter) error {
	// Protocol Type	4	'TRTP'	0x54 52 54 50
	// Sub-protocol Type	4		User defined
	// Version	2	1	Currently 1
	// Sub-version	2		User defined
	if _, err := rw.Write(ClientHandshake); err != nil {
		return fmt.Errorf("handshake write err: %w", err)
	}

	replyBuf := make([]byte, 8)
	if _, err := io.ReadFull(rw, replyBuf); err != nil {
		return fmt.Errorf("handshake read err: %w", err)
	}

	if bytes.Equal(replyBuf, ServerHandshake) {
		return nil
	}

	// In the case of an error, client and server close the connection.
	return fmt.Errorf("unexpected handshake response: %x", replyBuf)
}

// Send writes t to the server. If t is a request, its reply is later dispatched to the handler
// for t's type.
func (c *Client) Send(t Transaction) error {
	b, err := t.MarshalBinary()
	if err != nil {
		return fmt.Errorf("encode transaction: %w", err)
	}

	c.mu.Lock()
	conn := c.conn
	if conn != nil && t.IsReply == 0 {
		if c.pending == nil {
			c.pending = make(map[[4]byte]TranType)
		}
		c.pending[t.ID] = t.Type
	}
	c.mu.Unlock()
	if conn == nil {
		return ErrNotConnected
	}

	c.writeMu.Lock()
	_, err = conn.Write(b)
	c.writeMu.Unlock()
	if err != nil {
		return fmt.Errorf("error sending transaction: %w", err)
	}

	c.logger().Debug("Sent transaction", "type", tranTypeLabel(t.Type), "isReply", t.IsReply == 1, "bytes", len(b))

	return nil
}

// tranTypeLabel names t for logs, falling back to its number for unknown types.
func tranTypeLabel(t TranType) string {
	if name := t.Name(); name != "" {
		return name
	}
	return fmt.Sprint(binary.BigEndian.Uint16(t[:]))
}

// HandleTransaction dispatches t to the handler for its type and sends the transactions the
// handler returns. A reply is dispatched under the type of the request it answers.
func (c *Client) HandleTransaction(ctx context.Context, t *Transaction) error {
	if t.IsReply == 1 {
		c.mu.Lock()
		reqType, ok := c.pending[t.ID]
		delete(c.pending, t.ID)
		c.mu.Unlock()

		if !ok {
			return fmt.Errorf("no matching request for reply ID %v", t.ID)
		}
		t.Type = reqType
	}

	c.mu.Lock()
	handler, ok := c.handlers[t.Type]
	c.mu.Unlock()
	if !ok {
		c.logger().Debug("Unhandled transaction", "type", tranTypeLabel(t.Type))
		return nil
	}

	c.logger().Debug("Received transaction", "type", tranTypeLabel(t.Type), "isReply", t.IsReply == 1)
	outT, err := handler(ctx, c, t)
	if err != nil {
		c.logger().Error("error handling transaction", "type", tranTypeLabel(t.Type), "err", err)
	}
	for _, t := range outT {
		if err := c.Send(t); err != nil {
			return err
		}
	}

	return nil
}

// Disconnect stops the keepalive and closes the connection.
func (c *Client) Disconnect() error {
	c.mu.Lock()
	c.stopKeepAliveLocked()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close()
}

// HandleTransactions reads transactions from the connection and dispatches each with
// HandleTransaction until reading fails, for example because the connection closed. It returns
// the read error, which is io.EOF when the server closed the connection cleanly.
func (c *Client) HandleTransactions(ctx context.Context) error {
	conn := c.Conn()
	if conn == nil {
		return ErrNotConnected
	}
	r := bufio.NewReader(conn)
	for {
		t, err := ReadTransaction(r)
		if err != nil {
			return err
		}
		if err := c.HandleTransaction(ctx, t); err != nil {
			c.logger().Error("Error handling transaction", "err", err)
		}
	}
}
