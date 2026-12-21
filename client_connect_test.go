package hotline

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// acceptHandshakeServer starts a TCP listener that, for a single connection, plays the server side
// of the handshake (optionally sending a bad response) and then reads the login transaction the
// client sends.  The received login bytes are delivered on loginCh.  It returns the listener's
// address so the client can dial it.
func acceptHandshakeServer(t *testing.T, goodHandshake bool) (addr string, loginCh <-chan []byte) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	ch := make(chan []byte, 1)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		// Read the client handshake.
		hs := make([]byte, handshakeSize)
		if _, err := io.ReadFull(conn, hs); err != nil {
			return
		}

		if goodHandshake {
			_, _ = conn.Write(ServerHandshake)
		} else {
			_, _ = conn.Write([]byte{0, 0, 0, 0, 0, 0, 0, 1})
			return
		}

		// Read the login transaction that Connect sends next.
		buf := make([]byte, 4096)
		n, _ := conn.Read(buf)
		ch <- buf[:n]

		// Hold the connection open briefly so the client's keepalive goroutine has a live socket.
		time.Sleep(50 * time.Millisecond)
	}()

	return ln.Addr().String(), ch
}

func TestClient_Connect(t *testing.T) {
	t.Run("completes handshake and sends login", func(t *testing.T) {
		addr, loginCh := acceptHandshakeServer(t, true)

		c := newTestClient()
		c.Username = "testuser"

		require.NoError(t, c.Connect(t.Context(), addr, "admin", "password"))
		defer func() { _ = c.Disconnect() }()

		// Connect must establish the connection and arm the keepalive done channel.
		assert.NotNil(t, c.Conn())
		assert.NotNil(t, c.done)

		// The server should have received a well-formed login transaction carrying the
		// obfuscated credentials and the username.
		select {
		case raw := <-loginCh:
			var login Transaction
			err := login.UnmarshalBinary(raw)
			require.NoError(t, err)

			assert.Equal(t, TranLogin, login.Type)
			assert.Equal(t, "admin", login.GetField(FieldUserLogin).DecodeObfuscatedString())
			assert.Equal(t, "password", login.GetField(FieldUserPassword).DecodeObfuscatedString())
			assert.Equal(t, []byte("testuser"), login.GetField(FieldUserName).Data)
		case <-time.After(2 * time.Second):
			t.Fatal("server did not receive login transaction")
		}
	})

	t.Run("returns error when dial fails", func(t *testing.T) {
		// Reserve a port, then close the listener so nothing is accepting on it.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		addr := ln.Addr().String()
		require.NoError(t, ln.Close())

		c := newTestClient()
		err = c.Connect(t.Context(), addr, "admin", "password")
		assert.Error(t, err)
	})

	t.Run("returns error on bad handshake response", func(t *testing.T) {
		addr, _ := acceptHandshakeServer(t, false)

		c := newTestClient()
		err := c.Connect(t.Context(), addr, "admin", "password")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "handshake")
	})
}

func TestClient_HandleTransactions(t *testing.T) {
	t.Run("dispatches queued transactions then reports termination", func(t *testing.T) {
		// Two server-initiated transactions back to back, followed by EOF.
		var buf bytes.Buffer
		buf.Write(serializeTransaction(t, NewTransaction(TranChatMsg, [2]byte{0, 0}, NewField(FieldData, []byte("hi")))))
		buf.Write(serializeTransaction(t, NewTransaction(TranChatMsg, [2]byte{0, 0}, NewField(FieldData, []byte("there")))))

		c := newTestClient()
		c.SetConn(&clientMockConn{RBuf: &buf, WBuf: &bytes.Buffer{}})

		var got []string
		c.HandleFunc(TranChatMsg, func(_ context.Context, _ *Client, tr *Transaction) ([]Transaction, error) {
			got = append(got, string(tr.GetField(FieldData).Data))
			return nil, nil
		})

		err := c.HandleTransactions(context.Background())

		// At EOF the reader stops and HandleTransactions reports why.
		assert.ErrorIs(t, err, io.EOF)
		assert.Equal(t, []string{"hi", "there"}, got)
	})

	t.Run("handles transactions larger than a bufio.Scanner token", func(t *testing.T) {
		big := bytes.Repeat([]byte("x"), 60000)
		tran := NewTransaction(TranGetFileNameList, [2]byte{0, 0},
			NewField(FieldData, big), NewField(FieldData, big))
		buf := bytes.NewBuffer(serializeTransaction(t, tran))

		c := newTestClient()
		c.SetConn(&clientMockConn{RBuf: buf, WBuf: &bytes.Buffer{}})
		var fields int
		c.HandleFunc(TranGetFileNameList, func(_ context.Context, _ *Client, tr *Transaction) ([]Transaction, error) {
			fields = len(tr.Fields)
			return nil, nil
		})

		assert.ErrorIs(t, c.HandleTransactions(context.Background()), io.EOF)
		assert.Equal(t, 2, fields)
	})

	t.Run("returns read error", func(t *testing.T) {
		wantErr := errors.New("read boom")
		c := newTestClient()
		c.SetConn(&errorConn{err: wantErr})

		err := c.HandleTransactions(context.Background())
		assert.ErrorIs(t, err, wantErr)
	})
}

func TestClient_keepalive_stopsOnDone(t *testing.T) {
	c := newTestClient()
	done := make(chan struct{})

	returned := make(chan struct{})
	go func() {
		c.keepalive(done, defaultKeepAlive)
		close(returned)
	}()

	// Closing done must cause keepalive to return promptly (well before the 300s tick).
	close(done)

	select {
	case <-returned:
	case <-time.After(1 * time.Second):
		t.Fatal("keepalive did not return after done was closed")
	}
}

func TestClient_Login(t *testing.T) {
	t.Run("uses DialContext", func(t *testing.T) {
		addr, loginCh := acceptHandshakeServer(t, true)
		var dialed string
		c := newTestClient()
		c.IconID = 0x1234
		c.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			dialed = address
			var d net.Dialer
			return d.DialContext(ctx, network, address)
		}
		require.NoError(t, c.Connect(t.Context(), addr, "", ""))
		defer func() { _ = c.Disconnect() }()
		assert.Equal(t, addr, dialed)

		raw := <-loginCh
		var login Transaction
		require.NoError(t, login.UnmarshalBinary(raw))
		assert.Equal(t, []byte{0x12, 0x34}, login.GetField(FieldUserIconID).Data)
	})

	t.Run("gives up when the context ends", func(t *testing.T) {
		// A server that accepts the connection but never answers the handshake.
		clientConn, serverConn := net.Pipe()
		defer func() { _ = serverConn.Close() }()
		go func() { _, _ = io.Copy(io.Discard, serverConn) }()

		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		c := newTestClient()
		err := c.Login(ctx, clientConn, "", "")
		require.Error(t, err)
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

func TestClient_KeepAlive(t *testing.T) {
	// The server side of a login, then a count of the keepalives that follow it.
	serve := func(t *testing.T, conn net.Conn) <-chan int {
		got := make(chan int, 1)
		go func() {
			hs := make([]byte, handshakeSize)
			_, _ = io.ReadFull(conn, hs)
			_, _ = conn.Write(ServerHandshake)
			r := bufio.NewReader(conn)
			n := 0
			for {
				tran, err := ReadTransaction(r)
				if err != nil {
					got <- n
					return
				}
				if tran.Type == TranKeepAlive {
					n++
				}
			}
		}()
		return got
	}

	t.Run("sends keepalives at the interval", func(t *testing.T) {
		clientConn, serverConn := net.Pipe()
		got := serve(t, serverConn)
		c := newTestClient()
		c.KeepAlive = 10 * time.Millisecond
		require.NoError(t, c.Login(t.Context(), clientConn, "", ""))
		time.Sleep(100 * time.Millisecond)
		require.NoError(t, c.Disconnect())
		assert.Greater(t, <-got, 1)
	})

	t.Run("a new login stops the previous login's keepalive", func(t *testing.T) {
		c := newTestClient()
		c.KeepAlive = time.Hour

		connA, serverA := net.Pipe()
		serve(t, serverA)
		require.NoError(t, c.Login(t.Context(), connA, "", ""))
		first := c.done

		connB, serverB := net.Pipe()
		serve(t, serverB)
		require.NoError(t, c.Login(t.Context(), connB, "", ""))
		assert.True(t, isClosed(first), "first keepalive should be stopped")
		second := c.done

		connC, serverC := net.Pipe()
		serve(t, serverC)
		c.KeepAlive = -1
		require.NoError(t, c.Login(t.Context(), connC, "", ""))
		assert.True(t, isClosed(second), "a login without keepalives still stops the running one")
		assert.Nil(t, c.done)

		require.NoError(t, c.Disconnect())
		_ = connA.Close()
		_ = connB.Close()
	})

	t.Run("negative disables them", func(t *testing.T) {
		clientConn, serverConn := net.Pipe()
		got := serve(t, serverConn)
		c := newTestClient()
		c.KeepAlive = -1
		require.NoError(t, c.Login(t.Context(), clientConn, "", ""))
		time.Sleep(50 * time.Millisecond)
		require.NoError(t, c.Disconnect())
		assert.Equal(t, 0, <-got)
	})
}

func TestReadTransaction(t *testing.T) {
	t.Run("rejects an oversized body", func(t *testing.T) {
		header := make([]byte, tranHeaderLen)
		binary.BigEndian.PutUint32(header[12:16], MaxTransactionSize+1)
		_, err := ReadTransaction(bytes.NewReader(header))
		assert.ErrorContains(t, err, "exceeds")
	})

	t.Run("reports a truncated body", func(t *testing.T) {
		raw := serializeTransaction(t, NewTransaction(TranChatSend, [2]byte{}, NewField(FieldData, []byte("hello"))))
		_, err := ReadTransaction(bytes.NewReader(raw[:len(raw)-1]))
		assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	})

	t.Run("returns EOF between transactions", func(t *testing.T) {
		_, err := ReadTransaction(bytes.NewReader(nil))
		assert.ErrorIs(t, err, io.EOF)
	})
}

// errorConn is a net.Conn whose Read always fails with a non-EOF error, so a bufio.Scanner over it
// surfaces the error via Scanner.Err().
type errorConn struct {
	err error
}

func (e *errorConn) Read([]byte) (int, error)         { return 0, e.err }
func (e *errorConn) Write(b []byte) (int, error)      { return len(b), nil }
func (e *errorConn) Close() error                     { return nil }
func (e *errorConn) LocalAddr() net.Addr              { return nil }
func (e *errorConn) RemoteAddr() net.Addr             { return nil }
func (e *errorConn) SetDeadline(time.Time) error      { return nil }
func (e *errorConn) SetReadDeadline(time.Time) error  { return nil }
func (e *errorConn) SetWriteDeadline(time.Time) error { return nil }

func serializeTransaction(t *testing.T, tran Transaction) []byte {
	t.Helper()
	b, err := tran.MarshalBinary()
	require.NoError(t, err)
	return b
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
